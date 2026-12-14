# Kiwi float traversal experiment

The decoder's previous profile identified wire traversal and summary
decoding as the main Open costs. The new path batches validated traversal
of float arrays and, in indexed schemas, exact non-array homogeneous float
structs. Every float still consumes the original one- or four-byte encoding.
Nested container/array budgets remain unchanged. Truncated data follows
the scalar bounds-checked path; cancellation is checked at most every 512
float values. The scalar decoder and original record bytes are unchanged.

A randomized test compares offsets, read counts and success/failure with
the previous scalar skip operation, including truncated values and padding.
Existing large FIG and source-preservation regression tests also apply.
This does not skip required semantic summary decoding.

Initial experiment: seven measured alternating pairs after a warmup,
MyServer Linux amd64, Go 1.27.4, GOMAXPROCS=4, affinity 20,22,24,26.

| Fixture | Prior ordinary Open P50 | Float-skip P50 | Prior RSS median | Float-skip RSS median |
| --- | ---: | ---: | ---: | ---: |
| Slots | 4.28 ms | 4.44 ms | 5120 KiB | 5120 KiB |
| Gold Preview | 55.33 ms | 53.48 ms | 14720 KiB | 15360 KiB |
| Material3 | 515.58 ms | 469.19 ms | 152320 KiB | 152320 KiB |
| NuxtUI | 2734.36 ms | 2552.48 ms | 600960 KiB | 600960 KiB |

In a second experiment, the opt-in compact representation was compared
against the same float-skip executable's ordinary Open (six measured
pairs after one warmup). Compact still decodes and validates all nodes.

| Fixture | Ordinary P50 | Compact P50 | Ordinary RSS | Compact RSS |
| --- | ---: | ---: | ---: | ---: |
| Material3 | 502.71 ms | 557.47 ms | 152320 KiB | 114560 KiB |
| NuxtUI | 2453.25 ms | 2661.65 ms | 600320 KiB | 477760 KiB |

The compact path reduced RSS by about 25% and 20% but regressed latency.
It remains opt-in, and these memory results must not be substituted for the
default Open target. Raw samples are retained in the performance directory.

## Combined candidate, complete Open comparison

Twenty measured fresh processes per build, two warmup rounds, rotating
order across the three independently compiled binaries. Same host and
CPU affinity as above; ordinary full Open on all builds. Other local
regression tests ran concurrently. The raw sample file records hashes,
fixture sizes and every sample.

| Fixture | v0.1.4 P50 | Prior main P50 | Candidate P50 | Prior P95 | Candidate P95 |
| --- | ---: | ---: | ---: | ---: | ---: |
| Slots | 4.87 ms | 4.59 ms | 4.69 ms | 5.02 ms | 4.98 ms |
| Gold Preview | 88.97 ms | 58.08 ms | 54.26 ms | 68.52 ms | 59.72 ms |
| Material3 | 1489.60 ms | 545.49 ms | 515.80 ms | 644.90 ms | 597.42 ms |
| NuxtUI | 6347.97 ms | 2586.10 ms | 2509.72 ms | 2862.98 ms | 2665.90 ms |

The candidate reduces prior main's large-file P50 by 5.4% and 3.0%,
respectively. Default peak RSS median is unchanged from prior main:
152320 KiB and 600960 KiB. Against this run's v0.1.4 reference (185920
and 738880 KiB), RSS reductions are 18.1% and 18.7%. Absolute Open
and 30% RSS goals remain unmet. No compact-only or selected lookup
measurements are substituted for ordinary Open. The prior main's
Open code is identical in af9af34 and the measured 2981fee build.
Raw: [v1-layout-float-open-ab.json](raw/v1-layout-float-open-ab.json).
