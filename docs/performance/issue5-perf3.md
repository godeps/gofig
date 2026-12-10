# Issue #5 performance iteration: bounded parallel decode, packed native archives

Implementation commits: 19cdf62 (full Open performance), 836ebde (packed archive and source fragments), 6cf6bcf (adaptive small-canvas schema dispatch). Baseline: 09428f1. test host Xeon E5-2673 v4, Go 1.27.4, Linux amd64. Full Open A/B used GOMAXPROCS=4, pinned CPUs 76–79, twenty independent alternating runs per fixture and two warmups; not a private performance runner. Raw samples, fixture hashes and binary hashes are committed separately.

## Industry references and choices

- Kiwi schema compiler: https://github.com/evanw/kiwi — linear scan and schema-directed field traversal; GoFig compiles bounded dense field lookup only for larger decoded canvases and retains sparse-map fallback.
- FlatBuffers: https://flatbuffers.dev/tutorial/ — direct access and avoiding intermediate unpacked representations. GoFig uses typed scalar reads, source byte slices and contiguous node allocations; it does not claim to change the FIG wire encoding to FlatBuffers.
- OpenPencil: https://openpencil.dev/reference/file-format — FIG/Kiwi/Zstd pipeline and compression trade-offs; GoFig retains source data and uses bounded declared-size buffers.
- Penpot: https://help.penpot.app/technical-guide/developer/data-model/penpot-file-format/ — structured design records and separate media; GoFig now uses grouped canonical record blocks in the single-file container while Git directories retain one file per node.
- Go PGO: https://go.dev/doc/pgo — candidate for a later representative profile build; not needed to claim this measured speedup and not enabled here.

CPU profile before: Kiwi walk ~48% cumulative, readNode ~30%; allocation profile io.ReadAll ~46%. Changes: exact first-frame buffer for large Zstd streams (checks EOF, checksum, concatenated frames and cancellation), dense field dispatch, visitor-free nested skip path, typed scalars, bounded 256-record decode batches with deterministic serial commit, contiguous node allocation and record-index parent verification. Larger single-frame DecodeAll experiment was reverted because its allocation volume rose and latency improvement was not consistent.

## Complete SDK Open (20 alternating runs)

| Fixture | old P50 ms | new P50 ms | speedup | old P95 ms | new P95 ms | old peak RSS KiB | new peak RSS KiB |
|---|---:|---:|---:|---:|---:|---:|---:|
| slots | 4.92 | 4.76 | 1.03x | 8.29 | 8.47 | 7680 | 7680 |
| gold-preview | 88.76 | 58.50 | 1.52x | 103.49 | 85.38 | 22080 | 18560 |
| material3 | 1429.05 | 505.35 | 2.83x | 1549.23 | 571.69 | 256640 | 219520 |
| nuxtui | 6599.77 | 2577.51 | 2.56x | 6796.39 | 2637.65 | 884480 | 718720 |

| Fixture | allocation bytes old → new | allocation count old → new |
|---|---:|---:|
| slots | 1544888 → 1411224 | 10258 → 9433 |
| gold-preview | 20935352 → 12132536 | 109781 → 28002 |
| material3 | 277867360 → 164802312 | 2603718 → 360382 |
| nuxtui | 1174789088 → 660955232 | 9758445 → 1418500 |

Both real large fixtures pass the 2x full Open P50 target. Peak RSS is distinct from allocation volume and remains below the desired 30% reduction. The benchmark process reads the entire fixture into memory. A second file-backed ReaderAt test measures ordinary file-backed SDK Open (10 paired samples):

| Fixture | old → new P50 ms | old → new peak RSS KiB |
|---|---:|---:|
| material3 | 1425.00 → 472.19 | 184640 → 159360 |
| nuxtui | 6581.35 → 2644.22 | 739520 → 626560 |

## Small-canvas CLI (100 paired samples; final adaptive worktree later committed 6cf6bcf)

| Synthetic layers | help P95 old → new ms | inspect P95 old → new ms | rename/save P95 old → new ms |
|---|---:|---:|---:|
| 1 | 3.970 → 3.955 | 9.180 → 9.554 | 10.226 → 8.872 |
| 10 | 4.763 → 4.742 | 8.906 → 8.526 | 10.558 → 9.092 |
| 100 | 4.161 → 4.139 | 8.840 → 8.726 | 12.142 → 9.601 |
| 1000 | 3.872 → 3.812 | 17.025 → 11.747 | 22.478 → 21.134 |

The preceding 836ebde small run contained noisy relative regressions. The adaptive threshold avoids fixed dense schema-table allocation for canvases under 1 MiB; the repeated small matrix meets the initial absolute budgets and the 5% relative P95 limit on these cases. Do not infer universal P99 or all image-heavy cases.

## Native packed archive

Large archives use a version-2 physical container index and sorted, length-prefixed JSON blocks. Legacy archive reading and explicit legacy packing remain supported. Git directory layout and logical revision are unchanged. 5001 logical nodes: 1713045 bytes legacy vs 154341 bytes packed (same data, different compression/member layout), 3 packed ZIP entries. Five repeated in-process Go benchmarks, three operations per repetition, same 10001-node logical dataset per parent benchmark; not independent-process A/B.

| Operation | legacy median ms | packed median ms | speedup | legacy / packed B/op |
|---|---:|---:|---:|---:|
| write | 288.37 | 97.10 | 2.97x | 12123037 / 9893821 |
| open | 191.14 | 67.64 | 2.83x | 15725250 / 6746560 |

## Native rendering

| Scope | P50 ms | P95 ms |
|---|---:|---:|
| Fresh CLI, selected 100-layer frame, 512px | 33.40 | 46.85 |
| Same-session text edit + selected 100-layer frame, 512px | 15.61 | 26.67 |
| Same-session text edit + affected text layer, 512px | 12.12 | 13.70 |

Fresh CLI and affected-layer same-session targets passed (150 ms and 16 ms respectively). Full selected-frame redraw is still slower than 16 ms; do not claim incremental dirty-region rendering. PNG hash stability and changed-text output were checked.

## Validation and unresolved gates

- 19cdf62 complete pure Go and native Go suites passed; targeted race test passed. Serial/parallel decoded node equality checks preserve floating-point bits including original NaN sentinels; raw records and blobs, page hierarchy and order match. Large declared-size multi-frame and corrupted CRC tests passed.
- 836ebde complete pure Go and Linux native Go suites passed (259s / 265s); all four real source-preserving fixture round trips passed with the new archive implementation. Packed archive logical revision equivalence, legacy reading, deterministic output and malformed block rejection passed.
- 6cf6bcf adaptive dispatch targeted codec and CLI tests passed; 100 paired small-file samples are recorded. Latest full-suite and cross-platform verification must be attributed to the actual tested commit.
- Remaining: peak RSS 30% target (both full Open measurement variants still short), full selected-frame incremental redraw, remaining advanced native semantic editing including imported record structural mutations, all required feature/image-heavy and platform runtime acceptance, official Figma UI import acceptance, Actions workflow permission. No main merge or release tag.
