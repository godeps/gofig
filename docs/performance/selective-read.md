# Selective reads and validation performance — v0.1.7 investigation

Baseline: v0.1.6 / 9ab27fb. This iteration keeps the full editable-document
and export paths intact. It adds a separately named read-only operation;
a lookup is not a substitute for full Open or Validate. Design and
implementation references: [FlatBuffers](https://flatbuffers.dev/) (access
only the needed data rather than building an entire object graph),
[Go GC guide](https://go.dev/doc/gc-guide) (reduce live heap and pointers),
and [SkPicture](https://api.skia.org/classSkPicture.html) (recorded drawing
commands, a future option for dependency-aware scene caching).

## Implemented

- `fig.LookupLayer` and `codec.LookupLayer`: scan the FIG wire stream and
  compact structural index, validate hierarchy and the selected node,
  retain only the requested full layer and its ordered children. The
  compressed FIG canvas still requires decompression and a complete
  structural scan. It is not random access or a fully lazy editable model.
- `design.LookupRecord` / `LookupArchiveRecord`: direct confined native
  directory record access, legacy ZIP member access, bounded packed-v2
  block scanning without inflating asset or compatibility payloads. A
  directory read checks transaction-generation stability. Packed reads
  check the selected record and scanned block framing/IDs/counts/checksums.
  Other nodes' semantics, references and asset hashes are out of scope.
- `gofig lookup --input FILE --id ID`: explicit `validationScope` result.
  Existing query/validate/apply contracts are not weakened. No new file
  format version. An exact lookup has no implied whole-document revision.
- Native full validation: allocation-free lowercase hexadecimal checking;
  separate record-local and whole-graph checks; memoize deep ancestor chains
  while leaving the depth/cycle/orphan limits in place. Small shallow
  projects avoid allocating the depth memo.

## First paired FIG experiment

Linux amd64 / test host, Go 1.27.4, GOMAXPROCS=4, warm OS cache.
Alternating independent processes in the same candidate pure CLI build,
100 runs per small/medium case and 10 per large case, two warmups.
The chosen page's entire returned summary and live-node count match in
both commands. RSS is GNU time process peak, not cumulative allocations.

| Fixture | Full query P50 ms | Scoped lookup P50 ms | Full RSS KiB | Lookup RSS KiB |
|---|---:|---:|---:|---:|
| Slots | 10.32 | 9.80 | 9600 | 9600 |
| Gold Preview | 70.58 | 47.24 | 19200 | 15360 |
| Material3 | 558.12 | 503.62 | 157440 | 71040 |
| NuxtUI | 2797.84 | 2435.07 | 606080 | 290560 |

The 54.9% / 52.1% RSS reduction on the two large fixtures belongs only to
the scoped lookup workload. The original full Open 30% RSS target is
still open; no claim that reduced validation scope improves full Open.

## Native file lookup and full validation

10,001-node wide native synthetic design, same logical document; 3 repeated
Go benchmarks, 3 operations per repetition, medians. Directory and packed
archives are compared by operation scope:

| Operation | Full open median | Scoped record lookup median |
|---|---:|---:|
| Directory | 494.87 ms | 0.233 ms |
| Packed ZIP | 76.08 ms | 53.72 ms |

The directory result avoids a filesystem tree walk; packed v2 must still
inflate its node blocks. Do not claim the directory result is a speedup of
complete validation. A future packed index with authenticated/validated
block key ranges could make packed access more selective without changing
directory semantics.

A separate identical full-validation benchmark uses 100 chains of depth
100 plus a root page (10,001 nodes). Five repeats, 10 operations each.
v0.1.6 median 56.80 ms; candidate 14.65 ms, about 3.88x. Allocations
fall from 10,002 to 81 per operation, while total allocation bytes grow
from 160,032 to 873,528 because of the depth memo. This is a bounded
CPU/memory tradeoff for deep documents, not a universal memory reduction.
The full validator still checks every node, all parent links, limits and
asset/compatibility hashes.

## Rendering experiment — deliberately rejected for default build

Prototype commit 24d19d4 reused a bounded renderer-owned C-wire/byte/stop
scratch buffer under the renderer mutex. It re-encoded the complete frame,
never caching source nodes or rendered pixels. Exact encoded fields and
native pixel tests passed. For 1000 draws the median serialization
microbenchmark was 524.62 -> 320.50 microseconds, allocation bytes
613,105 -> 6,131 B/op (100-operation amortized, includes initial allocation).
However five alternating real text-edit sessions (100 edits/session)
showed no robust full-render benefit:

| Scope | Baseline median session P50/P95 | Prototype median session P50/P95 |
|---|---:|---:|
| 100-layer selected frame | 15.53 / 26.58 ms | 15.72 / 28.86 ms |
| Affected text layer | 12.67 / 13.98 ms | 12.42 / 13.77 ms |

Two alternating text outputs had identical PNG digests across versions
and distinct digests for the different texts. The full-frame P95 regression
exceeds 5%, so the production renderer was restored to v0.1.6 behavior
(commit c2b957b). Preserve the negative experiment; no scratch prototype
or stale frame cache is enabled in the release. Future incremental rendering
must model component/variable/layout dependencies, masks, blending and
effects, with full redraw as a pixel oracle. SkPicture-style command
reuse is a candidate, not a completed feature.

## Reproduction and acceptance

```sh
CGO_ENABLED=0 go build -trimpath -o /tmp/gofig ./cmd/gofig
python3 scripts/bench/lookup_ab.py --binary /tmp/gofig --commit "$(git rev-parse HEAD)" --output /tmp/lookup.json
go test ./codec -run 'TestLookupLayerMatchesFullOpen|TestFastPageDirectoryMatchesFullIndex'
go test ./design -run 'TestLookup|TestValidationDepthMemo'
go test ./design -run '^$' -bench 'BenchmarkNativeLookup|BenchmarkNativeValidateDeep' -benchmem
```

The new scoped path is verified against four real FIGs, both native
archive variants and a Git directory. It tests transaction-busy/cancelled
reads, invalid IDs, depth and cycle rejection, and deliberately verifies
that full validation still rejects corruption outside the selected scope.
The small/large cases are separate. Raw runs and render experiment logs are
retained under raw/v017-*. Shared-host timing noise must be reported
explicitly; do not present a noisy tail regression as a passed gate.

Remaining: complete editable-model RSS 30%, hot/cold full-model architecture,
packed block direct-index research, dependency-aware dirty-region rendering,
advanced native editing, official Figma UI and other-platform runtime
acceptance, CI workflow permission. No claim of issue #5 completion.

## 20-pair large-fixture repeat

Fixed pure build 24d19d4 (native-only prototype does not affect pure CLI), same binary and selected outputs. Large cases use 20 pairs, small cases 100 pairs.

| Fixture | Full P50/P95 ms | Lookup P50/P95 ms | Full/lookup RSS KiB |
|---|---:|---:|---:|
| slots | 23.90 / 276.63 | 19.25 / 277.00 | 9600 / 9600 |
| gold-preview | 68.74 / 130.09 | 46.75 / 107.03 | 19200 / 15360 |
| material3 | 534.67 / 600.50 | 491.34 / 538.43 | 157440 / 71040 |
| nuxtui | 2666.99 / 2898.68 | 2393.82 / 2470.33 | 606080 / 290560 |

Large-fixture peak RSS results reproduced exactly. Small cases in the second run show significant shared-host tail noise (Slots >270ms for both commands); this run cannot establish an absolute or relative small P95 gate. The first 100-pair small experiment is also retained. Existing full query API and default full semantic validation are unchanged.

## Release verification

Full pure Go suite, Go Vet and module verification passed on 24d19d4;
the subsequent renderer-only revert does not affect the pure build.
Final Linux amd64 native full suite passed on c2b957b (exit 0), using
the pinned Skia/Yoga environment and validated local font manifest.
All six pure CLI platform builds passed; Linux amd64 execution passed.
Non-Linux runtime and official Figma UI import remain unverified.
