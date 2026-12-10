# GoFig performance engineering handbook

## Principles

GoFig optimizes the complete editable-document path, not a screenshot or
metadata-only substitute. Preserve original FIG bytes/records where promised,
validate the same graph and references, and keep small-file latency independent
of large-file throughput. Native (.gofig) and FIG are different formats and
must be compared separately. Git directories are the collaborative source;
packed archives are a physical representation of the same logical records.

## Established techniques (v0.1.5)

- Decode Zstd known output sizes into bounded buffers, preserving EOF,
  checksums, cancellation and concatenated-frame fallback.
- Compile dense field dispatch only for sufficiently large schemas/canvases;
  use typed scalar reads and source slices. Small canvases skip the fixed
  compilation cost.
- Scan serially and decode independent node summaries in bounded 256-record
  batches; commit in source order. Contiguous node allocation, record-index
  ancestry checks and a small queue reduce GC and synchronization costs.
- For metadata-only inspect, use a compact page-directory scan. Do not compare
  it with full SDK Open.
- Batch edits in one transaction. Reuse original raw records and maintain
  atomic save / journaled directory updates.
- Group canonical JSON in large native ZIP archives (physical container v2);
  preserve the logical revision, compatibility fragments, and original
  assets. Keep one node per file in the Git working directory.
- Render explicitly selected layers when the operation permits. Full redraw
  is not the same as dirty-region compositing.

## Evidence and conclusions

The measured baseline is v0.1.4 / 09428f1. On the recorded reference machine
with GOMAXPROCS=4 and 20 independent alternating runs, Material3 complete
Open P50 improved 1429.05→505.35ms (2.83x), NuxtUI 6599.77→2577.51ms (2.56x).
The synthetic 1/10/100/1000-layer small-file P95 inspect/save budgets passed
in the adaptive run; 512px fresh CLI rendering and affected-layer rendering
were 46.85ms and 13.70ms P95 on their measured commits. The 10001-node packed
archive benchmarks improved median write/open by 2.97x/2.83x. These are
historical measurements of the implementation commits, not a claim for every
machine, file or future release.

Peak RSS is separate from cumulative B/op. The large-fixture Open RSS
reduction has not reached 30%. All advanced native editing, full dirty-region
redraw, official Figma UI import and other-platform runtime verification
remain open in #5. A staged release may ship verified functionality without
claiming the entire issue is accepted.

Detailed evidence:
- [initial baseline](baseline.md)
- [source fidelity and SDK evidence](issue5-followup.md)
- [parallel decoding and packed archive evidence](issue5-perf3.md)
- [raw results](raw/)
- [native format contract](../native-format.md)
- [Go runtime tuning, PGO and measured tradeoffs](go-runtime-tuning.md)
- [Scoped reads, full graph validation and render buffer reuse](selective-read.md)

## Reproducible workflow

Use fixed Go toolchain, build tags, renderer dependencies, font hashes,
fixture hashes, CPU affinity and GOMAXPROCS. Separate fresh processes,
warm filesystem cache and same-session benchmarks. Report P50/P95, sample
count, errors, B/op, allocs/op, process peak RSS and output sizes. Do not
clear the shared host's filesystem caches or change its global kernel/GC
configuration. Measure current and candidate on the same inputs in alternating
order; retain raw samples. For small paths use at least 100 samples, large
paths at least 20 for formal latency acceptance; treat smaller experiments
as exploratory. Rerun noisy results on an isolated runner.

```sh
CGO_ENABLED=0 go test . -run '^$' -bench BenchmarkDesignOpen -benchmem
go test . -run '^$' -bench BenchmarkDesignOpen -cpuprofile open.cpu -memprofile open.mem
go tool pprof -top -cum open.cpu
go tool pprof -top -sample_index=alloc_space open.mem
go tool pprof -top -sample_index=inuse_space open.mem
go build -gcflags='-m=2' ./codec
go test -race ./codec -run TestParallelDecodeMatchesSerial
```

See scripts/bench/ab.py, sdk_open.py, openfile/, batch.py and renderloop/.
Use identical source and output semantics; check raw records, graph and
render hashes before accepting an optimization. Run pure and native suites,
vet and cross-platform builds. A build is not a platform runtime test.

## Go tuning policy

Use the official [GC guide](https://go.dev/doc/gc-guide), [PGO guide](https://go.dev/doc/pgo)
and [diagnostics](https://go.dev/doc/diagnostics) as the methodology. Measure
allocation sites, retained objects, GC CPU and blocking before adjusting
runtime settings. GOGC trades CPU for heap headroom; GOMEMLIMIT is a soft
runtime limit, not RSS or a hard cap, and does not include all native
allocations. Never set a hardcoded process-wide GC policy in the SDK. CLI
or service operators may use measured environment presets; leave headroom
for Skia/native memory. PGO profiles must represent realistic workloads,
be tied to source/toolchain, and be validated against a no-PGO build and
holdout workloads. Avoid committing profiles containing private design data.
No performance claim is based only on a compiler flag or theoretical gain.
- [Compact editable FIG model and conservative rendering patches](compact-model-and-patches.md)
- [Long-session compaction, indexed archives and incremental preview](long-session-and-incremental.md)
