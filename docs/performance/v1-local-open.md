# Local full SDK Open, 2026-12-14

The input is an unmodified real FIG and the SDK uses ordinary file-backed
Open, not structural lookup, prepared data or compact-only Open. The
baseline is v0.1.4 / 09428f1; the candidate is the resource/export worktree
based on 378d8f0. The candidate did not change the FIG Open implementation.
Binary hashes, fixture SHA256 values and all 20 alternating fresh-process
samples after two warmup pairs are in
[raw/v1-next-sdk-filebacked-ab.json](raw/v1-next-sdk-filebacked-ab.json).

MyServer Linux amd64, Go 1.27.4, CGO disabled, GOMAXPROCS=4, process CPU
affinity 20,22,24,26. The filesystem cache was warmed, without dropping
machine-wide caches. Other local tests were active; these are empirical
results from a shared host, not an isolated performance service.

| Fixture | Baseline Open P50 | Candidate Open P50 | Candidate P95 | Peak RSS median, baseline -> candidate |
| --- | ---: | ---: | ---: | ---: |
| Slots | 5.80 ms | 5.19 ms | 6.60 ms | 5.00 -> 5.00 MiB |
| Gold Preview | 91.73 ms | 60.98 ms | 98.72 ms | 18.44 -> 14.38 MiB |
| Material3 | 1517.23 ms | 549.00 ms | 623.19 ms | 184.38 -> 148.75 MiB |
| NuxtUI | 6391.05 ms | 2628.69 ms | 2915.55 ms | 721.56 -> 586.88 MiB |

The relative large-file Open target (at least 2x vs v0.1.4) is achieved
for these two inputs. The roadmap's absolute targets of 350 ms / 1.5 s
and 30% peak RSS reduction are not met. RSS includes the Go runtime.
Do not report cumulative allocation bytes or an indexed lookup as RSS
or full document open.

Reproduce using the same source for both builds: copy
scripts/bench/fileopen/main.go into a temporary directory, then from each
checkout build that file with CGO_ENABLED=0 and Go 1.27.4. Alternate
the resulting executables against the same verified fixture, with
`taskset -c 20,22,24,26 /usr/bin/time -f %M <binary> <fixture>`.
Use two warmup pairs followed by at least 20 measured pairs and record
both the JSON elapsedNs and process peak RSS for every sample.

## Follow-up experiments

CPU and allocation profiles on NuxtUI (3 full Open benchmark iterations)
showed 2.55 s/op, 630.7 MB allocated/op and 1,418,433 allocs/op.
Node decode workers and declared-size decompression buffers accounted for
about 46% and 36% of sampled cumulative allocation space, respectively.
The wire traversal and summary decoding dominate CPU. These are not
retained heap figures.

A separate unmerged experiment captured only summary fields during the
validated wire scan and replaced the temporary font-feature map with
fixed slots. Every decoded node and preserved record/blob was compared
with full-field capture on Slots, Gold, Material3 and NuxtUI. Seven measured
alternating pairs after one warmup:

| Fixture | Current P50 | Experiment P50 | Current RSS median | Experiment RSS median |
| --- | ---: | ---: | ---: | ---: |
| Slots | 4.43 ms | 4.34 ms | 5,120 KiB | 5,120 KiB |
| Gold | 54.43 ms | 55.06 ms | 14,720 KiB | 15,360 KiB |
| Material3 | 524.03 ms | 588.72 ms | 152,320 KiB | 148,480 KiB |
| NuxtUI | 2713.90 ms | 2913.29 ms | 600,320 KiB | 588,800 KiB |

Rejected because large Open regressed despite modest memory reductions.
Raw results: [filter experiment](raw/v1-local-filter-experiment.json).
The experimental code is not merged into main. This is not the original
20-pair reference comparison.

## Local latency samples (2981fee)

The local_latency benchmark creates and reopens a 1,000-layer synthetic
FIG, then measures an in-process ID lookup or a transaction with one
actual rename and readback. The 1024px raster case contains 5,000 integer
rectangles, one changed fill, 128px replacement tiles and PNG encoding.
Initial creation/open and initial full raster are excluded. Go 1.27.4,
GOMAXPROCS=4, CGO disabled, CPU affinity 20,22,24,26; other host tests
were active.

| Operation | Measured samples | P50 | P95 | Proposed P95 |
| --- | ---: | ---: | ---: | ---: |
| Layer lookup | 1,000 | 0.00080 ms | 0.00080 ms | <=1 ms |
| Rename transaction | 200 | 0.06466 ms | 0.23681 ms | <=5 ms |
| Tile update + PNG | 100 | 14.17199 ms | 15.82778 ms | <=16 ms |

These admitted synthetic cases meet the stated latency budgets in this
run. This does not establish those budgets for every real small file or
complex edit. Raw data: [v1-local-latency.json](raw/v1-local-latency.json).
Reproduce: build ./scripts/bench/local_latency and run on the same host.
