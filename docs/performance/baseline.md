# Issue #5 performance evidence (initial milestone)

Baseline: v0.1.4 / 09428f1. test host Linux amd64, Intel Xeon E5-2673 v4,
80 logical CPUs, Go 1.27.4. Existing real fixtures are used; see fixture
manifest. Build the baseline and candidate independently. Do not time go run.

```sh
CGO_ENABLED=0 go build -o /tmp/gofig ./cmd/gofig
python3 scripts/bench/cli.py --binary /tmp/gofig --fixture testdata/fixtures/gold-preview.fig --id 1:36 --samples 100 --commit "$(git rev-parse HEAD)" --output result.json
go test . -run '^$' -bench 'BenchmarkDesignOpen|BenchmarkSmallDesignEdit' -benchmem
go test ./design -run '^$' -bench BenchmarkNativeSmall -benchmem
```

Initial exploratory runs on the same host (not interleaved, while other
tasks may have been running; not formal acceptance):

| Gold Preview, P95 | v0.1.4 | first candidate |
|---|---:|---:|
| help | 6.236 ms | 6.193 ms |
| inspect | 140.626 ms | 136.338 ms |
| rename + save | 316.267 ms | 298.615 ms |

Open microbench exploratory (different sample counts, 5 vs 10): Gold
110.301 → 88.460 ms/op, 20,938,296 → 13,214,878 B/op after bounded small-frame
preallocation; allocation reduction is promising but not an accepted A/B
result. The small-frame path preserves streaming fallback for multi-frame
input. Metadata-only inspect now decodes structural fields and validates
the hierarchy instead of constructing full paint/typography summaries.
The full compatibility validator remains separate.

Pending: interleaved full-size matrix, cold disk cache, p99 with sufficient
samples, RSS/native profiling, real batch baseline, all formal XS/S/M/L
targets, and regression runner calibration. Do not infer all-size
improvements from a few fixtures. The Issue remains open.

## Interleaved A/B on implementation commit 0a153be

100 fresh-process samples per version and operation, GOMAXPROCS=4, warmed filesystem cache. Shared host; other tasks active. Raw samples and binary/fixture hashes are in raw/. P95 in milliseconds:

| Fixture | Operation | v0.1.4 | Candidate | Change |
|---|---|---:|---:|---:|
| gold-preview.fig | help | 10.07 | 10.64 | +5.6% |
| gold-preview.fig | inspect | 149.00 | 96.45 | -35.3% |
| gold-preview.fig | renameSave | 299.22 | 279.87 | -6.5% |
| slots.fig | help | 5.25 | 5.40 | +2.8% |
| slots.fig | inspect | 11.88 | 11.41 | -4.0% |
| slots.fig | renameSave | 17.03 | 17.18 | +0.9% |

Gold metadata inspect improved substantially but remains over the 50 ms target. Gold edit/save and help also miss their target in this run. The tiny slots fixture is within the initial inspect and edit/save latency budgets, while help and rename did not improve materially. This is not overall acceptance.
