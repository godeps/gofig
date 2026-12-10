# Go runtime tuning — v0.1.6 investigation

## Scope and sources

This iteration uses the v0.1.5 implementation as the baseline, not v0.1.4.
The staged release keeps the verified full Open improvements, packed native
archive, source preservation, and Git collaboration intact. We follow the
official Go [GC guide](https://go.dev/doc/gc-guide),
[PGO guide](https://go.dev/doc/pgo),
[diagnostics](https://go.dev/doc/diagnostics), and
[performance wiki](https://go.dev/wiki/Performance). Related design principles:
[Kiwi single-scan format](https://github.com/evanw/kiwi), FlatBuffers'
avoidance of intermediate unpacking, and the earlier GoFig performance handbook.

Measured reference: test host Linux amd64, Xeon E5-2673 v4, Go 1.27.4,
GOMAXPROCS=4, fixed CPU affinity per experiment, file-backed SDK Open.
All figures are empirical for these files and machine. The server is shared;
do not infer universal latency from an experiment during heavy load.

## Profile and retained optimization

The initial CPU profile shows readNodeInto (~46% cumulative), Kiwi skip/walk,
primitive decoding, hierarchy linking, and GC work. Allocation space is
dominated by the node allocation batches (~47%) and declared decompressed
data buffers (~31%). These are cumulative allocations, not live heap or RSS.

The retained source change packs pointer/aligned fields together and scalar
flags at the end of codec.Node. Names, types, semantics and the serialized
Kiwi layout are unchanged. On this 64-bit Go ABI, reflect.Type.Size reports
1032 -> 960 bytes (-6.98%). This is not unsafe memory or a global runtime
policy. A user who serialized the public struct directly may observe a
different JSON property order; the FIG and GoFig wire contracts do not
depend on that order. No public API field was removed.

Five alternating independent file-backed Open samples per build (one warmup),
all at GOGC=100/GOMAXPROCS=4:

| Fixture | v0.1.5 P50 | Compact P50 | v0.1.5 RSS | Compact RSS |
|---|---:|---:|---:|---:|
| Material3 | 515.9ms | 518.7ms | 160000 KiB | 152320 KiB |
| NuxtUI | 2598.4ms | 2566.9ms | 627200 KiB | 600960 KiB |

This is a modest memory improvement (4.8% / 4.2% incremental RSS reduction),
not a new 2x claim. Latency was essentially unchanged in this small sample.
The original 30% peak RSS target remains open. More effective next steps:
compact internal node/cold-property representation, selective/lazy decode
with explicit full-validation equivalence, bounded scene/layout cache,
and true dirty-region rendering. Measure before changing public APIs.

## Go runtime and compiler experiments

PGO feeds CPU profiles into Go's compiler. The first exploratory 3-sample
file-backed Open matrix used a CPU profile of a mixed real fixture workload
on the baseline. Material3 P50 526.5 -> 450.7ms; NuxtUI 2550.9 -> 2293.3ms.
This is workload-specific exploratory evidence, not a default build claim.
The profile is not committed or shipped. Runtime matrix results:

| Case | Material3 median ms / RSS KiB | NuxtUI median ms / RSS KiB |
|---|---:|---:|
| Baseline GOGC=100, P=4 | 526.5 / 158720 | 2550.9 / 627200 |
| PGO, baseline | 450.7 / 159360 | 2293.3 / 626560 |
| GOGC=50 | 540.5 / 157440 | 2673.5 / 622080 |
| GOGC=75 | 515.3 / 158080 | 2793.0 / 625920 |
| GOGC=150 | 474.4 / 158720 | 2639.8 / 636160 |
| GOMAXPROCS=2 | 687.2 / 158080 | 2948.6 / 625280 |

Do not hardcode these runtime settings into a library or CLI.
GOMEMLIMIT is a soft Go-runtime limit, not a hard RSS cap; Skia/Yoga and
other native memory need separate headroom. Process/container operators
may test a memory budget and GC tradeoffs for their own workloads. Avoid
host-wide sysctl changes, forced GC, unsafe aliasing, or unbounded pools.

### Reproducible PGO training

```sh
# Linux, Go version pinned to the project toolchain.
GOMAXPROCS=4 GOPROXY=off scripts/bench/train_pgo.sh /tmp/gofig-synthetic.pgo
CGO_ENABLED=0 go build -pgo=off -trimpath -o /tmp/gofig-off ./cmd/gofig
CGO_ENABLED=0 go build -pgo=/tmp/gofig-synthetic.pgo -trimpath -o /tmp/gofig-pgo ./cmd/gofig
```

The trainer uses deterministic generated 10/1k/10k/100k layer files, then
profiles real inspect/query/rename-save dispatcher calls. It does not read
private real designs. The trainer's workload is intentionally separate from
held-out real FIGs. Compare PGO/off builds on the same source, inputs,
environment and outputs; include both tiny and large files. Profile training
is optional; no global compiler or runtime policy is imposed by the SDK.

## Rejected experiments

- Specialize the exact GUID/matrix/vector structs and font-feature lookup:
  ordinary build did not demonstrate consistent speedup; NuxtUI 2550.9 ->
  2682.7ms in the 3-sample matrix. Removed the implementation.
- Bounded per-worker short-string interning: reduced allocation counts and
  a little RSS, but NuxtUI median 2710.6ms vs compact 2566.9ms in paired
  samples. Removed; no new cache or retention risks in release.
- Large streaming Zstd fastest-level save (tested together with the
  fixed-structure experiment): Material3 1522.6 ->1421.6ms, NuxtUI
  6690.3 ->6596.7ms, NuxtUI file size 85713940 ->87208863 bytes. The
  incremental benefit was not consistent enough to change compression
  policy. Removed rather than shipping a marginal size/latency tradeoff.

All raw results retained in raw/v016-*; rejected experiments are not part
of the released code. Preserve the distinction between code changes,
runtime flags, workload-specific PGO and production acceptance.

## Synthetic PGO holdout and small-file regressions

The actual CLI query benchmark compared v0.1.5, compact non-PGO and compact synthetic-PGO builds with identical JSON outputs. Ten independent large-fixture samples per build, 100 per small/medium case. Synthetic profile excluded the real held-out designs. Host load rose during the run; the small cases have unusually noisy tails and cannot prove a universal no-regression gate.

| Fixture | v0.1.5 P50 / P95 ms | compact P50 / P95 ms | optional PGO P50 / P95 ms |
|---|---:|---:|---:|
| xs | 74.29 / 355.95 | 93.47 / 281.35 | 105.78 / 418.55 |
| gold | 85.82 / 196.46 | 87.68 / 177.90 | 84.73 / 198.20 |
| material3 | 534.54 / 743.94 | 574.19 / 609.94 | 487.63 / 588.20 |
| nuxtui | 2758.50 / 2957.58 | 2828.26 / 3160.21 | 2335.66 / 2607.66 |

PGO large-query median improved 8.8% and 15.3% relative to v0.1.5 in this run; compact without PGO mainly saves memory. The normal SDK/CLI build remains unchanged in compiler and GC policy. Optional PGO binary passed an actual create/apply/pack/export/validate/editable-text round trip. Profile SHA256 (not committed): 0c56b0fb548237f65d74d7fa246d60642455ab1f24872569897dd8c4df0c82a1.

Normal non-PGO small-file CLI, 100 paired samples per case, separate CPU affinity:

| Synthetic layers | help P95 old → new ms | inspect P95 old → new ms | rename/save P95 old → new ms |
|---|---:|---:|---:|
| 1 | 6.591 → 6.755 | 13.663 → 13.912 | 10.874 → 12.415 |
| 100 | 5.119 → 4.935 | 12.294 → 11.696 | 15.628 → 14.616 |
| 1000 | 6.239 → 5.395 | 16.175 → 16.197 | 40.483 → 35.286 |

All these absolute small-file latency budgets passed; 1-layer rename/save has a relative P95 regression on this shared-host run (10.874 → 12.415ms), so the full relative regression gate remains unresolved. We retain the memory-layout improvement and explicitly track the relative latency gate rather than claim that every operation is faster.

## Release verification

Retained source implementation 1fa8d12 (plus documentation-only commits):
CGO_ENABLED=0 go test ./... passed; Linux amd64 go test -tags gofig_native
-p 4 ./... passed using the validated 27-face test manifest and pinned
Skia/Yoga dependencies. Go vet, go mod verify, and six pure CLI cross builds
(Linux/macOS/Windows amd64/arm64) passed. Linux amd64 actual execution
and optional PGO editable FIG round-trip smoke passed. Other-platform
runtime acceptance remains distinct from cross-compilation. The original
benchmark/compatibility goals in #5 remain tracked; a staged release is
not a declaration of full issue completion.
