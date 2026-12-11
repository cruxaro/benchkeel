#!/bin/sh
# Generate measured inputs for the controlled checksum regression.
set -eu
if [ "$#" -ne 2 ]; then
    echo 'Usage: example/run.sh BENCHKEEL_BINARY NEW_OUTPUT_DIRECTORY' >&2
    exit 2
fi
benchkeel="$1"
out="$2"
mkdir "$out"
project="$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)"
out="$(CDPATH= cd -- "$out" && pwd)"
case "$benchkeel" in
  /*) ;;
  *) benchkeel="$(CDPATH= cd -- "$(dirname "$benchkeel")" && pwd)/$(basename "$benchkeel")" ;;
esac
cd "$project"
export GOMAXPROCS=1 GOTOOLCHAIN=local GOPROXY=off
go test -c -p=1 -trimpath -o "$out/checksum.test" ./example
compiler="$(go env GOVERSION)"
for side in baseline candidate; do
    if [ "$side" = baseline ]; then BENCHKEEL_VARIANT=base; else BENCHKEEL_VARIANT=slow; fi
    export BENCHKEEL_VARIANT
    "$benchkeel" measure -samples 7 -warmup 1 -timeout 4s -label "$side" -workload sha256-512b -go-version "$compiler" \
        "$out/checksum.test" '-test.run=^$' '-test.bench=^BenchmarkChecksum$' -test.benchtime=100ms > "$out/$side.json"
    "$out/checksum.test" '-test.run=^$' '-test.bench=^BenchmarkChecksum$' \
        -test.benchtime=340ms -test.cpuprofile="$out/$side.pb.gz" > "$out/$side-profile-benchmark.txt"
done
unset BENCHKEEL_VARIANT
status=0
"$benchkeel" compare -baseline-profile "$out/baseline.pb.gz" -candidate-profile "$out/candidate.pb.gz" \
    "$out/baseline.json" "$out/candidate.json" > "$out/comparison.json" || status=$?
test "$status" -eq 1
status=0
"$benchkeel" compare -format html -baseline-profile "$out/baseline.pb.gz" -candidate-profile "$out/candidate.pb.gz" \
    "$out/baseline.json" "$out/candidate.json" > "$out/comparison.html" || status=$?
test "$status" -eq 1
printf 'Captured and compared real checksum workloads in %s\n' "$out"
