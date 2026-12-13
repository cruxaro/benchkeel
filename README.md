# Benchkeel

Benchkeel compares repeated Go benchmark measurements and CPU profiles. Use it
to check whether a change exceeds a practical latency threshold and identify
which call stacks gained or lost share of sampled CPU time.

Build with Go 1.25 or later on macOS or Linux. The build works offline.

Download the [v0.1.0 source archive and SHA-256 manifest](https://github.com/cruxaro/benchkeel/releases/tag/v0.1.0)
with access to the private repository. Verify the archive with
`shasum -a 256 -c SHA256SUMS` before extracting it. Run the commands below
from the extracted directory or a source checkout.

```sh
GOPROXY=off go install ./cmd/benchkeel
benchkeel compare old.txt new.txt
benchkeel compare -format html -baseline-profile old.pb.gz -candidate-profile new.pb.gz old.txt new.txt > comparison.html
```

A benchmark file can contain ordinary Go benchmark output or the JSON produced
by `benchkeel measure`. Select a benchmark by its exact name with `-bench`
when the two files share multiple benchmarks. Variants with a different CPU
suffix or sub-benchmark name are separate identities.

```sh
benchkeel measure -samples 7 -warmup 1 -workload index-100k -go-version "$(go env GOVERSION)" -label baseline \
  ./trusted-bench.test '-test.run=^$' '-test.bench=^BenchmarkIndex$' -test.benchtime=120ms > baseline.json
```

The run starts a new process per sample. Each invocation must emit exactly one
`ns/op` observation per benchmark. Compile the test command before measuring.
Collect CPU profiles separately so profiling overhead stays out of the timed
run. See [the real injected-regression example](example/run.sh) for a complete
measurement, profile capture, JSON comparison and HTML report.

A comparison exits 0 for inconclusive results or improvements, 1 when a
regression passes the configured threshold, 2 for invalid input, and 3 for
incomparable or insufficient runs. JSON is suitable for CI. The offline HTML
report adds a sample distribution, environment checklist, differential flame
graph, and a searchable stack inspector.

See [input and measurement details](docs/measurement.md) and [security boundaries](SECURITY.md).

![Measured checksum regression with a selected CPU stack](docs/regression.png)
