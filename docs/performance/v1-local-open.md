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
