# Engineering discussion

- **What is compared?** The exact benchmark identity and metric unit across
  repeat groups. A captured environment mismatch precludes a latency verdict.
- **How is uncertainty preserved?** The bootstrap samples each run independently
  and measures a distribution of median changes. A practical threshold and
  evidence interval are separate.
- **How do recursive stacks remain distinct?** Each frame is a child of its
  call-path context in the tree. Recursive occurrences create deeper frames.
  Only the final frame receives self weight for a sample.
- **Why normalize profile width?** Profiles can be sampled for different
  lengths. Their per-side CPU totals normalize shares before laying out the
  differential frames, while the inspector retains self CPU estimates.
- **How would this change at scale?** Add paired designs and multiple-testing
  controls, live process/environment telemetry, pprof symbolization support
  with binary identity, and report pruning by a documented error bound.
- **What did review find?** The initial importer accepted measurements printed
  by a failed process and allowed conflicting workload tags to be overwritten.
  The parser now rejects failed benchmark output and conflicting metadata.
  A subprocess regression test verifies that an ordinary worker stops with
  its parent at the timeout.
