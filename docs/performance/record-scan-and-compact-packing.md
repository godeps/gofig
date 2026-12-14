# Direct record capture and parallel compact packing

Source base cceb6d8; implementation e09e484. MyServer Linux amd64,
Go 1.27.4, CGO disabled, GOMAXPROCS=4, CPU affinity 20,22,24,26.
Seven measured fresh-process pairs (or rotating triples) after one
warmup. Each sample is a complete file-backed SDK Open. Other work
on the shared host may affect measurements. Compare within each
experiment; do not mix medians from different runs.

The direct message-record scanner captures field spans without the
per-field visitor dispatch. It retains schema lookup, recursive wire
validation, the field-count and container budgets, source bytes,
record order, and cancellation. The randomized scalar/visitor oracle
compares accepted/rejected inputs, record bytes, fields and cursor
accounting. Struct records retain the existing visitor path.

The optional compact model packs immutable summaries in existing
decode workers. Each worker has a bounded stack-layout intern map and
reusable scratch. Serial commit still checks duplicate IDs and assigns
record indexes in source order. The ordinary model remains the default.
The full and compact models, serial and parallel compact packing,
source records/blobs and public node values are checked on actual
Material3 and NuxtUI fixtures.

## Ordinary Open: direct record scan

| Fixture | Previous P50 | Direct scan P50 | RSS median (both) |
| --- | ---: | ---: | ---: |
| Slots | 4.30 ms | 4.36 ms | 5120 KiB |
| Gold Preview | 52.05 ms | 50.04 ms | 14720 KiB |
| Material3 | 478.04 ms | 463.22 ms | 152320 KiB |
| NuxtUI | 2513.93 ms | 2386.51 ms | 600960 KiB |

## Compact Open: worker-side packing

| Fixture | Previous compact P50 | New compact P50 | New ordinary P50 | Compact RSS old/new | Ordinary RSS |
| --- | ---: | ---: | ---: | ---: | ---: |
| Material3 | 572.24 ms | 505.66 ms | 473.43 ms | 114560/115840 KiB | 152320 KiB |
| NuxtUI | 2670.33 ms | 2445.52 ms | 2484.80 ms | 478080/476800 KiB | 600960 KiB |

Compact P50 improves 11.6% and 8.4% in the rotating triple comparison.
NuxtUI compact approaches ordinary latency while using roughly 20.7%
less peak RSS. Material3 compact is still about 6.8% slower than
ordinary. These are complete validated editable documents, not indexed
lookups. Keep compact opt-in. The ordinary absolute latency and RSS
targets remain unmet.

## Rejected experiments

Exact schema typed scalar structs and fixed feature dispatch had no
consistent large-file improvement: Material3 465.92 -> 477.13 ms,
NuxtUI 2397.38 -> 2480.61 ms. A dense selected-field capture table,
tested against the direct scanner, gave Material3 449.28 -> 448.47 ms
but NuxtUI 2551.28 -> 2644.01 ms and Gold 52.86 -> 56.89 ms.
Neither experimental code path is included in the candidate.

Raw samples are in raw/v1-open-*.json. This increment does not claim
full performance acceptance, native ARM64 execution, official Figma
editor acceptance, or a v1.0.0 release.
