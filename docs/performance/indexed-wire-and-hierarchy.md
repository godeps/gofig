# Indexed wire operations and record-indexed hierarchy

Source base 62344c4, tested code 8b7cfa3f1a6026ad561bc23d9ed84f3b92c32b9c.
MyServer Linux amd64, Go 1.27.4, CGO=0, GOMAXPROCS=4, CPU affinity
20,22,24,26. All measurements are full file-backed ordinary editable
SDK Open with the source file retained. No hosted Actions.

The large indexed Kiwi schema precomputes scalar wire kinds. Scalar
skips avoid the extra dynamic type dispatch; the fast float skip uses
one bounds check when both original reads can safely succeed. The
ordinary and indexed wire paths preserve the original record spans,
unknown fields, depth/array/container budgets, read accounting and
cancellation checkpoints. The ordinary large hierarchy construction
uses transient record-index tables for parent checks and sibling
sorting rather than repeatedly hashing source IDs. It retains exact
source-order stable sorting, missing-parent behavior, slot exclusions,
root/page checks, cycle and depth limits. The tables are not retained
by the document. Compact remains opt-in, with its existing layout
and materialization semantics.

Verification includes 20,000 deterministic scalar wire cases,
float read-boundary/cancellation comparisons, 500 synthetic hierarchy
cases, and full Material3/NuxtUI old/new hierarchy comparison. Existing
serial/parallel decode and full/compact model equivalence tests passed.

## Complete ordinary Open

Twenty measured fresh processes per build after two warmup pairs,
alternating build order; other local regression tests were active.
Raw samples include fixture and binary SHA256.

| Fixture | Previous P50 | Candidate P50 | Previous P95 | Candidate P95 | Previous RSS median | Candidate RSS median |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Slots | 4.592 ms | 4.672 ms | 6.978 ms | 7.358 ms | 5120 KiB | 5760 KiB |
| Gold Preview | 55.541 ms | 52.630 ms | 94.257 ms | 84.891 ms | 14720 KiB | 15360 KiB |
| Material3 | 484.232 ms | 426.579 ms | 546.870 ms | 512.253 ms | 152320 KiB | 153600 KiB |
| NuxtUI | 2526.918 ms | 2100.986 ms | 2645.445 ms | 2254.412 ms | 600960 KiB | 604800 KiB |

Material3 P50 is 11.9% lower and NuxtUI P50 is 16.9% lower.
The transient hierarchy indexes increase measured peak RSS slightly;
the default absolute Open and RSS targets remain unmet.

## Small fixture retest

After the other full regression suites finished, repeat 100 measured
alternating pairs after three warmups. This is a separate run; its
medians must not be substituted into the 20-pair table.

| Fixture | Previous P50 | Candidate P50 | Previous P95 | Candidate P95 |
| --- | ---: | ---: | ---: | ---: |
| Slots | 3.815 ms | 3.803 ms | 4.321 ms | 4.285 ms |
| Gold Preview | 48.328 ms | 45.305 ms | 54.252 ms | 50.043 ms |

The earlier Slots tail regression did not reproduce. Small fixture RSS
medians are still 640 KiB higher in this run; no memory improvement is
claimed.

## Isolated experiments

Seven alternating measured pairs after one warmup. Compare only within
each run. Precompiled scalar wire dispatch reduced Material3 from
431.345 to 399.858 ms, NuxtUI from 2421.902 to 2120.945 ms. The initial
hierarchy experiment on top of that path reduced Material3 from
422.491 to 385.670 ms, NuxtUI from 2171.882 to 1971.849 ms. The combined
final table includes the subsequent transient allocation reduction.

Rejected: scalar-reader inline/tail experiment regressed Material3
450.261 -> 467.644 ms and NuxtUI 2307.173 -> 2411.129 ms. Compact
enum-group interning was tested separately on top of 8b7cfa3.
Material3 compact P50 485.054 -> 450.536 ms, peak RSS median
115840 -> 112640 KiB; NuxtUI compact P50 2130.320 -> 2109.262 ms,
peak RSS median 476800 -> 480640 KiB. The required large memory
improvement was not established; it remains a local experiment, not
included in the merged candidate. Neither default storage policy nor
public APIs changed.

Raw files: performance/raw/v1-summary-*.json. The source fixture and
binary data are not committed.
