package benchkeel

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"io"
	"math"
	"reflect"
	"strings"
	"testing"
)

func RunWithCPU(cpu string, values ...float64) Run {
	return Run{Version: 1, Env: map[string]string{"goos": "darwin", "goarch": "arm64", "pkg": "demo", "cpu": cpu, "workload": "fixed"},
		Latency: map[string][]float64{"BenchmarkWork-1": values}}
}

func TestEffectUncertaintyAndEnvironment(t *testing.T) {
	a := RunWithCPU("M2", 97, 99, 100, 100, 102, 104, 106)
	b := RunWithCPU("M2", 141, 142, 143, 144, 145, 146, 149)
	report, err := Compare(a, b, "", 5)
	if err != nil || report.Status != "regression" || report.Interval.Low < 30 || report.Interval.High > 55 || math.Abs(report.Effect-44) > 1e-9 {
		t.Fatalf("unexpected effect %+v, %v", report, err)
	}
	again, err := Compare(a, b, "", 5)
	if err != nil || !reflect.DeepEqual(report, again) {
		t.Fatal("bootstrap is not deterministic")
	}
	noise, err := Compare(a, RunWithCPU("M2", 98, 99, 101, 101, 102, 105, 107), "", 5)
	if err != nil || noise.Status != "inconclusive" {
		t.Fatalf("sample noise classified as a change: %+v, %v", noise, err)
	}
	changed := RunWithCPU("other", b.Latency["BenchmarkWork-1"]...)
	incomparable, err := Compare(a, changed, "", 5)
	if err != nil || incomparable.Status != "incomparable" || incomparable.Interval != nil {
		t.Fatal(incomparable, err)
	}
	short, err := Compare(a, RunWithCPU("M2", 110, 112), "", 5)
	if err != nil || short.Status != "insufficient_samples" {
		t.Fatal(short, err)
	}
}

func TestBenchmarkTextReader(t *testing.T) {
	const input = "goos: darwin\ngoarch: arm64\npkg: example\ncpu: Apple M2\n" +
		"BenchmarkScan/512-1\t1000\t57.23 ns/op\t0 B/op\t0 allocs/op\n" +
		"BenchmarkScan/512-1 1000 58.01 ns/op\nPASS\n"
	got, err := DecodeRun(strings.NewReader(input))
	if err != nil || got.Env["cpu"] != "Apple M2" ||
		!reflect.DeepEqual(got.Latency["BenchmarkScan/512-1"], []float64{57.23, 58.01}) {
		t.Fatal(got, err)
	}
	for _, bad := range []string{input + "cpu: other\n", input + "BenchmarkScan 10 NaN ns/op\n", input + "BenchmarkScan 0 1 ns/op\n", input + "FAIL\n", input + "FAIL\texample/pkg\n", input + "Unit ns/op better=higher\n"} {
		if _, err := DecodeRun(strings.NewReader(bad)); err == nil {
			t.Fatal("malformed input accepted")
		}
	}
	const alias = `{"version":1,"verſion":2,"environment":{},"ns_per_op":{"BenchmarkScan":[1]}}`
	if _, err := DecodeRun(strings.NewReader(alias)); err == nil {
		t.Fatal("noncanonical JSON field was accepted")
	}
}

func scalar(dst []byte, number int, value uint64) []byte {
	dst = binary.AppendUvarint(dst, uint64(number)<<3)
	return binary.AppendUvarint(dst, value)
}

func blob(dst []byte, number int, value []byte) []byte {
	dst = binary.AppendUvarint(dst, uint64(number)<<3|2)
	dst = binary.AppendUvarint(dst, uint64(len(value)))
	return append(dst, value...)
}

func wrapped(t testing.TB, data []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	zip := gzip.NewWriter(&out)
	if _, err := zip.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zip.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func profileFixture(t testing.TB, locationID uint64) []byte {
	t.Helper()
	var p []byte
	for _, str := range []string{"", "cpu", "nanoseconds", "root", "inner", "inlined"} {
		p = blob(p, 6, []byte(str))
	}
	p = blob(p, 1, scalar(scalar(nil, 1, 1), 2, 2))
	for i := uint64(1); i <= 3; i++ {
		p = blob(p, 5, scalar(scalar(nil, 1, i), 2, i+2))
	}
	p = blob(p, 4, blob(scalar(nil, 1, 10), 4, scalar(nil, 1, 1)))
	loc := blob(scalar(nil, 1, 11), 4, scalar(nil, 1, 3))
	loc = blob(loc, 4, scalar(nil, 1, 2))
	p = blob(p, 4, loc)
	s := blob(nil, 1, binary.AppendUvarint(binary.AppendUvarint(nil, locationID), 10))
	p = blob(p, 2, scalar(s, 2, 42))
	return wrapped(t, p)
}

func TestPprofInlineOrderAndBounds(t *testing.T) {
	raw := profileFixture(t, 11)
	got, err := DecodeProfile(bytes.NewReader(raw))
	if err != nil || !reflect.DeepEqual(got, []Stack{{Frames: []string{"root", "inner", "inlined"}, Nanos: 42}}) {
		t.Fatal(got, err)
	}
	for _, bad := range [][]byte{profileFixture(t, 19), raw[:len(raw)-5], append(bytes.Clone(raw), 1), wrapped(t, []byte{255})} {
		if _, err := DecodeProfile(bytes.NewReader(bad)); err == nil {
			t.Fatal("accepted malformed profile")
		}
	}
	if _, err := DecodeProfile(io.LimitReader(zero{}, MaxProfileBytes+1)); err == nil {
		t.Fatal("accepted oversized compressed data")
	}
}

type zero struct{}

func (zero) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestFlameSelfAndInclusive(t *testing.T) {
	left := []Stack{{[]string{"main", "work", "work"}, 20}, {[]string{"main", "work"}, 30}, {[]string{"main", "io"}, 50}}
	right := []Stack{{[]string{"main", "work"}, 70}, {[]string{"main", "io"}, 30}}
	graph, err := BuildFlame(left, right)
	if err != nil {
		t.Fatal(err)
	}
	byName := graph.Root.Children[0].Children
	if graph.Root.Before != 100 || graph.Root.After != 100 || graph.Nodes != 5 ||
		byName[0].Name != "io" || byName[0].BeforeSelf != 50 || byName[0].AfterSelf != 30 ||
		byName[1].Before != 50 || byName[1].BeforeSelf != 30 || byName[1].AfterSelf != 70 ||
		byName[1].Children[0].BeforeSelf != 20 {
		t.Fatalf("incorrect independent stack totals: %+v %+v", byName[0], byName[1])
	}
}

func FuzzDecodeProfile(f *testing.F) {
	f.Add(profileFixture(f, 11))
	f.Add([]byte{31, 139})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) <= 1024 {
			_, _ = DecodeProfile(bytes.NewReader(data))
		}
	})
}

func BenchmarkCompare(b *testing.B) {
	left := RunWithCPU("M2", 97, 99, 100, 100, 102, 104, 106)
	right := RunWithCPU("M2", 141, 142, 143, 144, 145, 146, 149)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if report, err := Compare(left, right, "", 5); err != nil || report.Status != "regression" {
			b.Fatal(report, err)
		}
	}
}
