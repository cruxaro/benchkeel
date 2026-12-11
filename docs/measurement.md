# Measurement and profile comparison

## Measurements

The reader accepts the `ns/op` metric in standard Go benchmark output with
the normal lower-is-better convention.
It recognizes `goos`, `goarch`, `cpu`, `pkg`, `goversion`, and `workload`
metadata. A mismatch in any common recorded field makes the runs incomparable.
Missing fields are reported. Add a workload label and preserve benchmark
arguments, machine state, compiler version and relevant runtime
configuration in the evidence for meaningful comparisons.
[Benchmark format](https://go.googlesource.com/proposal/+/master/design/14313-benchmark-format.md)

The point estimate is the candidate median divided by the baseline median,
expressed as percentage change. The interval uses 1,600 deterministic
independent bootstrap resamples of both medians. With fewer than five
observations on either side, the interval is unavailable. When the lower
bound exceeds the practical threshold, the result is a regression. When its
upper bound is below the negative threshold, the result is an improvement.
Other overlaps are inconclusive. The interval is approximate and assumes
that samples within each run represent comparable observations. Persistent
thermal or execution-order effects can violate that assumption.
[Benchmark methodology](https://users.elis.ugent.be/~leeckhou/papers/oopsla07-stat.pdf)

Run native suites under unchanged conditions and record the timing order.
Build and profile the workloads separately. This tool compares one workload
at a time and does not adjust for repeated comparisons across workloads.

## CPU profiles

Input is a single gzip-compressed pprof record containing a `cpu/nanoseconds`
sample type. Profiles with explicit keep/drop frame filters are outside
this scope. The decoder uses bounded protobuf field iteration and resolves
sample locations to function names, preserving sample order, recursion and
inlined order. The tree keeps both inclusive and self weight for each run.
Frames align by symbol name within an ordered call path. Unresolved locations
are grouped under a visible marker, and same-named functions in different
binaries can merge.
[pprof schema](https://github.com/google/pprof/blob/main/proto/profile.proto)

Flame width is the sum of a frame's baseline and candidate shares divided by
the same sum for the zoom root. Color represents the absolute difference in
shares of each run's sampled CPU total. Empty space in a stack level includes
self time. A profile delta is a difference in sampled activity and is
insufficient to establish which change caused a regression.
[Flame graphs](https://www.brendangregg.com/blog/2014-11-09/differential-flame-graphs.html)

Limits include 2 MiB for benchmark files, 512 observations per benchmark,
128 benchmark identities, 8 MiB compressed and 32 MiB expanded for each
profile, 128 frames per expanded sample stack and 32,000 differential nodes.
