// Package benchkeel compares repeated benchmark measurements and CPU profiles.
package benchkeel

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	MaxRunBytes   = 2 << 20
	maxSamples    = 512
	maxBenchmarks = 128
)

type Run struct {
	Version int                  `json:"version"`
	Label   string               `json:"label,omitempty"`
	Env     map[string]string    `json:"environment"`
	Latency map[string][]float64 `json:"ns_per_op"`
}

var metadataKeys = []string{"goos", "goarch", "cpu", "pkg", "goversion", "workload"}

func DecodeRun(reader io.Reader) (Run, error) {
	body, err := io.ReadAll(io.LimitReader(reader, MaxRunBytes+1))
	if err != nil {
		return Run{}, err
	}
	if len(body) > MaxRunBytes || !utf8.Valid(body) {
		return Run{}, errors.New("expected UTF-8 benchmark data under 2 MiB")
	}
	if bytes.HasPrefix(bytes.TrimSpace(body), []byte("{")) {
		if err := runKeys(json.NewDecoder(bytes.NewReader(body)), 0, false); err != nil {
			return Run{}, err
		}
		var run Run
		d := json.NewDecoder(bytes.NewReader(body))
		d.DisallowUnknownFields()
		if err := d.Decode(&run); err != nil {
			return Run{}, err
		}
		if err := d.Decode(new(json.RawMessage)); err != io.EOF {
			return Run{}, errors.New("expected one benchmark run")
		}
		return run, run.Validate()
	}
	return readGoText(body)
}

func readGoText(body []byte) (Run, error) {
	run := Run{Version: 1, Env: map[string]string{}, Latency: map[string][]float64{}}
	lines := bufio.NewScanner(bytes.NewReader(body))
	lines.Buffer(make([]byte, 4096), 16<<10)
	for lines.Scan() {
		line := lines.Text()
		if line == "FAIL" || strings.HasPrefix(line, "FAIL\t") {
			return Run{}, errors.New("benchmark output reports a failed test process")
		}
		units := strings.Fields(line)
		if len(units) >= 3 && units[0] == "Unit" && units[1] == "ns/op" {
			for _, metadata := range units[2:] {
				if strings.HasPrefix(metadata, "better=") && metadata != "better=lower" {
					return Run{}, errors.New("ns/op must use the lower-is-better convention")
				}
			}
		}
		if key, value, ok := strings.Cut(line, ":"); ok && recognized(key) {
			value = strings.TrimSpace(value)
			if existing, found := run.Env[key]; found && existing != value {
				return Run{}, fmt.Errorf("benchmark input contains multiple values for %s", key)
			}
			run.Env[key] = value
			continue
		}
		if !strings.HasPrefix(line, "Benchmark") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 4 || len(fields)%2 != 0 {
			return Run{}, errors.New("malformed benchmark result line")
		}
		repetitions, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil || repetitions == 0 {
			return Run{}, errors.New("invalid benchmark iteration count")
		}
		name := fields[0]
		found := false
		for i := 2; i+1 < len(fields); i += 2 {
			if fields[i+1] != "ns/op" {
				continue
			}
			number, err := strconv.ParseFloat(fields[i], 64)
			if found || err != nil || !latency(number) {
				return Run{}, errors.New("invalid or repeated ns/op measurement")
			}
			found = true
			values := run.Latency[name]
			if len(values) == maxSamples || (len(values) == 0 && len(run.Latency) == maxBenchmarks) {
				return Run{}, errors.New("benchmark measurement limits exceeded")
			}
			run.Latency[name] = append(values, number)
		}
	}
	if err := lines.Err(); err != nil {
		return Run{}, err
	}
	return run, run.Validate()
}

func runKeys(d *json.Decoder, depth int, names bool) error {
	if depth > 5 {
		return errors.New("benchmark run exceeds JSON nesting limit")
	}
	token, err := d.Token()
	if err != nil {
		return err
	}
	switch token {
	case json.Delim('{'):
		seen := make(map[string]bool)
		for d.More() {
			keyToken, err := d.Token()
			if err != nil {
				return err
			}
			key, ok := keyToken.(string)
			if !ok || seen[key] || !names && strings.IndexFunc(key, func(c rune) bool {
				return !(c >= 'a' && c <= 'z' || c == '_')
			}) != -1 {
				return errors.New("invalid, noncanonical or repeated benchmark run field")
			}
			seen[key] = true
			if err := runKeys(d, depth+1, depth == 0 && key == "ns_per_op"); err != nil {
				return err
			}
		}
	case json.Delim('['):
		for d.More() {
			if err := runKeys(d, depth+1, false); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	_, err = d.Token()
	return err
}

func recognized(key string) bool {
	for _, item := range metadataKeys {
		if item == key {
			return true
		}
	}
	return false
}

func printable(value string, max int) bool {
	if len(value) > max || !utf8.ValidString(value) {
		return false
	}
	for _, ch := range value {
		if ch < 32 || ch == 127 {
			return false
		}
	}
	return true
}

func latency(x float64) bool {
	return !math.IsNaN(x) && !math.IsInf(x, 0) && x >= 1e-9 && x <= 1e15
}

func (r Run) Validate() error {
	if r.Version != 1 || len(r.Latency) == 0 || len(r.Latency) > maxBenchmarks ||
		!printable(r.Label, 128) || len(r.Env) > len(metadataKeys) {
		return errors.New("invalid version, label, or number of benchmarks")
	}
	for key, value := range r.Env {
		if !recognized(key) || !printable(value, 256) {
			return errors.New("invalid environment metadata")
		}
	}
	for name, values := range r.Latency {
		if !strings.HasPrefix(name, "Benchmark") || !printable(name, 256) ||
			strings.ContainsAny(name, " \t") || len(values) < 1 || len(values) > maxSamples {
			return errors.New("invalid benchmark name or sample count")
		}
		for _, sample := range values {
			if !latency(sample) {
				return errors.New("invalid latency observation")
			}
		}
	}
	return nil
}
