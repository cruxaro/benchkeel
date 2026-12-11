package benchkeel

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"unicode/utf8"
)

const (
	MaxProfileBytes        = 8 << 20
	MaxDecodedProfileBytes = 32 << 20
	maxProfileEntries      = 65536
	maxStackDepth          = 128
	maxStackFrames         = 500000
)

type Stack struct {
	Frames []string
	Nanos  uint64
}

type field struct {
	number, wire int
	integer      uint64
	text         []byte
}

type rawSample struct{ locations, values []uint64 }
type location struct {
	id        uint64
	functions []uint64
}
type profileFunction struct{ id, name uint64 }
type sampleKind struct{ kind, unit uint64 }

type rawProfile struct {
	strings   []string
	functions map[uint64]profileFunction
	locations map[uint64]location
	samples   []rawSample
	kinds     []sampleKind
}

func DecodeProfile(reader io.Reader) ([]Stack, error) {
	data, err := io.ReadAll(io.LimitReader(reader, MaxProfileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxProfileBytes {
		return nil, errors.New("compressed profile exceeds 8 MiB")
	}
	buffer := bytes.NewReader(data)
	unzip, err := gzip.NewReader(buffer)
	if err != nil {
		return nil, fmt.Errorf("expected gzip-compressed pprof: %w", err)
	}
	unzip.Multistream(false)
	defer unzip.Close()
	body, err := io.ReadAll(io.LimitReader(unzip, MaxDecodedProfileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > MaxDecodedProfileBytes || buffer.Len() != 0 {
		return nil, errors.New("profile must contain one gzip member at most 32 MiB after decoding")
	}
	p := rawProfile{functions: map[uint64]profileFunction{}, locations: map[uint64]location{}}
	if err := fields(body, p.read); err != nil {
		return nil, err
	}
	return p.stacks()
}

func fields(raw []byte, use func(field) error) error {
	for len(raw) > 0 {
		tag, count := binary.Uvarint(raw)
		if count <= 0 || tag>>3 == 0 || tag>>3 >= 1<<29 {
			return errors.New("invalid profile field tag")
		}
		raw = raw[count:]
		f := field{number: int(tag >> 3), wire: int(tag & 7)}
		switch f.wire {
		case 0, 2:
			value, n := binary.Uvarint(raw)
			if n <= 0 {
				return errors.New("invalid profile field varint")
			}
			raw = raw[n:]
			if f.wire == 0 {
				f.integer = value
			} else {
				if value > uint64(len(raw)) {
					return errors.New("truncated profile field")
				}
				f.text, raw = raw[:int(value)], raw[int(value):]
			}
		case 1, 5:
			length := 4
			if f.wire == 1 {
				length = 8
			}
			if length > len(raw) {
				return errors.New("truncated fixed-width profile field")
			}
			f.text, raw = raw[:length], raw[length:]
		default:
			return errors.New("unsupported profile wire type")
		}
		if err := use(f); err != nil {
			return err
		}
	}
	return nil
}

func numbers(current []uint64, f field, max int) ([]uint64, error) {
	if f.wire == 0 {
		if len(current) == max {
			return nil, errors.New("profile repeated numeric limit exceeded")
		}
		return append(current, f.integer), nil
	}
	if f.wire != 2 {
		return nil, errors.New("profile array has wrong wire type")
	}
	for data := f.text; len(data) > 0; {
		n, size := binary.Uvarint(data)
		if size <= 0 || len(current) == max {
			return nil, errors.New("invalid or oversized packed profile field")
		}
		current = append(current, n)
		data = data[size:]
	}
	return current, nil
}

func scalars(data []byte, expected map[int]*uint64) error {
	seen := make(map[int]bool, len(expected))
	return fields(data, func(f field) error {
		out, ok := expected[f.number]
		if !ok {
			return nil
		}
		if f.wire != 0 || seen[f.number] {
			return errors.New("invalid or repeated profile scalar")
		}
		seen[f.number] = true
		*out = f.integer
		return nil
	})
}

func (p *rawProfile) read(f field) error {
	if f.number == 7 || f.number == 8 {
		if f.wire != 0 || f.integer != 0 {
			return errors.New("pprof keep_frames and drop_frames filters are outside the supported CPU profile format")
		}
	}
	switch f.number {
	case 1, 2, 4, 5, 6:
		if f.wire != 2 {
			return errors.New("profile record has wrong wire type")
		}
	}
	switch f.number {
	case 1:
		var kind sampleKind
		if len(p.kinds) >= 32 {
			return errors.New("too many profile sample types")
		}
		if err := scalars(f.text, map[int]*uint64{1: &kind.kind, 2: &kind.unit}); err != nil {
			return err
		}
		p.kinds = append(p.kinds, kind)
	case 2:
		var s rawSample
		if len(p.samples) >= maxProfileEntries {
			return errors.New("too many profile samples")
		}
		err := fields(f.text, func(f field) error {
			var err error
			switch f.number {
			case 1:
				s.locations, err = numbers(s.locations, f, maxStackDepth)
			case 2:
				s.values, err = numbers(s.values, f, 32)
			}
			return err
		})
		if err != nil {
			return err
		}
		p.samples = append(p.samples, s)
	case 4:
		loc, err := readLocation(f.text)
		if err != nil {
			return err
		}
		if _, found := p.locations[loc.id]; found || loc.id == 0 || len(p.locations) >= maxProfileEntries {
			return errors.New("missing, duplicate, or excessive profile locations")
		}
		p.locations[loc.id] = loc
	case 5:
		var fn profileFunction
		if len(p.functions) >= maxProfileEntries {
			return errors.New("too many profile functions")
		}
		if err := scalars(f.text, map[int]*uint64{1: &fn.id, 2: &fn.name}); err != nil {
			return err
		}
		if _, found := p.functions[fn.id]; found || fn.id == 0 {
			return errors.New("missing or duplicate profile function")
		}
		p.functions[fn.id] = fn
	case 6:
		if len(p.strings) >= maxProfileEntries || len(f.text) > 4096 || !utf8.Valid(f.text) {
			return errors.New("invalid or excessive profile strings")
		}
		p.strings = append(p.strings, string(f.text))
	}
	return nil
}

func readLocation(data []byte) (location, error) {
	var loc location
	err := fields(data, func(f field) error {
		switch f.number {
		case 1:
			if f.wire != 0 || loc.id != 0 || f.integer == 0 {
				return errors.New("invalid location ID")
			}
			loc.id = f.integer
		case 4:
			if f.wire != 2 || len(loc.functions) >= maxStackDepth {
				return errors.New("invalid or excessive inlined frames")
			}
			var id uint64
			if err := scalars(f.text, map[int]*uint64{1: &id}); err != nil {
				return err
			}
			loc.functions = append(loc.functions, id)
		}
		return nil
	})
	return loc, err
}

func (p rawProfile) stacks() ([]Stack, error) {
	if len(p.strings) == 0 || p.strings[0] != "" {
		return nil, errors.New("missing initial empty profile string")
	}
	cpu := -1
	for i, kind := range p.kinds {
		if kind.kind >= uint64(len(p.strings)) || kind.unit >= uint64(len(p.strings)) {
			return nil, errors.New("sample type references a missing string")
		}
		if p.strings[kind.kind] == "cpu" && p.strings[kind.unit] == "nanoseconds" {
			if cpu != -1 {
				return nil, errors.New("ambiguous CPU sample type")
			}
			cpu = i
		}
	}
	if cpu < 0 {
		return nil, errors.New("expected the CPU nanosecond sample type")
	}
	var stacks []Stack
	var frames int
	for _, s := range p.samples {
		if len(s.locations) == 0 || len(s.values) != len(p.kinds) || s.values[cpu] > math.MaxInt64 {
			return nil, errors.New("invalid CPU sample cardinality or weight")
		}
		stack := Stack{Nanos: s.values[cpu]}
		for i := len(s.locations) - 1; i >= 0; i-- {
			loc, found := p.locations[s.locations[i]]
			if !found {
				return nil, errors.New("sample references a missing location")
			}
			if len(loc.functions) == 0 {
				stack.Frames = append(stack.Frames, "[unresolved location]")
			}
			for j := len(loc.functions) - 1; j >= 0; j-- {
				fn, ok := p.functions[loc.functions[j]]
				if !ok || fn.name >= uint64(len(p.strings)) {
					return nil, errors.New("location references a missing function or name")
				}
				name := p.strings[fn.name]
				if name == "" {
					name = "[unnamed function]"
				}
				if !printable(name, 1024) {
					return nil, errors.New("invalid profile symbol")
				}
				stack.Frames = append(stack.Frames, name)
			}
			if len(stack.Frames) > maxStackDepth {
				return nil, errors.New("expanded CPU stack exceeds depth limit")
			}
		}
		frames += len(stack.Frames)
		if frames > maxStackFrames {
			return nil, errors.New("profile exceeds total stack frame limit")
		}
		if stack.Nanos != 0 {
			stacks = append(stacks, stack)
		}
	}
	if len(stacks) == 0 {
		return nil, errors.New("CPU profile has no weighted samples")
	}
	return stacks, nil
}
