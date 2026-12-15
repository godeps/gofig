# Adaptive editable FIG Open — 2026-12-15

Implemented and tested at bcd335fe4264990b71096a7e28a0d11973d9b112;
previous main 7ae078a9657657dd1cb7c6538c12b50dac182d34.
MyServer Linux amd64, Go 1.27.4, CGO=0, GOMAXPROCS=4, CPU affinity
20,22,24,26. The comparison is the full file-backed SDK Open with the
source retained, not an index-only scan or a prepared-bundle operation.

The large decompression path overlaps bounded, validated prefix decoding
with decompression, discards provisional results if final integrity checks
fail, and retains the concatenated-frame fallback. SDK Open uses compact
summaries at 16,384 or more source records; small files remain expanded.
OpenExpanded selects the expanded representation and OpenCompact forces
compact storage. The direct codec.OpenDocument API remains expanded.
Compact interning and variable resource/ancestry access avoid unnecessary
summary materialization. Record preservation and validation are retained.

## Comparison against previous main

Twenty fresh processes per binary, two warmup pairs, alternating order.
Peak RSS is the operating-system process peak, reported as median MiB.
Input and binary SHA256 and per-run samples are in
[raw large results](raw/v016-open-large-20261215.json).

| Fixture | Previous P50 (ms) | Candidate P50 (ms) | Previous P95 (ms) | Candidate P95 (ms) | Peak RSS previous / candidate (MiB) |
| --- | ---: | ---: | ---: | ---: | ---: |
| Material3 | 382.003 | 269.722 | 420.759 | 282.595 | 150.00 / 103.75 |
| NuxtUI | 2033.919 | 1426.919 | 2182.354 | 1712.976 | 590.00 / 440.00 |

## Comparison against original engineering reference

The reference source is v0.1.4 / 09428f1de893f47785b0602476a20232505dca89.
Separate twenty-pair run; do not combine samples with the above table.

| Fixture | Reference P50 (ms) | Candidate P50 (ms) | Peak RSS reference / candidate (MiB) | RSS reduction |
| --- | ---: | ---: | ---: | ---: |
| Material3 | 1374.322 | 314.229 | 180.625 / 101.875 | 43.6% |
| NuxtUI | 6362.621 | 1369.337 | 723.125 / 440.000 | 39.2% |

The measured large-file P50 targets (350 ms / 1500 ms) and 30% peak
RSS reduction against the original reference are met on these inputs.
The measurements are from a shared host and do not establish latency
for every file or all edit/traversal workloads.
[Raw reference results](raw/v016-open-reference-20261215.json).

## Small-file repeat

The initial 100-pair run measured Slots P50 4.117 -> 4.139 ms,
P95 4.663 -> 4.878 ms; Gold Preview P50 47.864 -> 49.878 ms,
P95 55.334 -> 60.043 ms. To assess the tail change before tagging,
a separate 100-pair run on the same binaries and fixtures was performed:

| Fixture | Previous P50 (ms) | Candidate P50 (ms) | Previous P95 (ms) | Candidate P95 (ms) | Peak RSS previous / candidate (MiB) |
| --- | ---: | ---: | ---: | ---: | ---: |
| Slots | 4.075 | 4.188 | 4.940 | 5.055 | 5.000 / 5.000 |
| Gold Preview | 49.656 | 50.682 | 55.960 | 58.432 | 14.375 / 15.000 |

The repeat shows P95 increases of 2.3% and 4.4%, respectively; the
initial Gold Preview 8.5% increase did not reproduce at that magnitude.
Small-file overhead is not eliminated. Retain the tested implementation
for the substantial large-file gains; continue monitoring small files.
[Initial samples](raw/v016-open-small-20261215.json) and
[repeat samples](raw/v016-open-small-retest-20261215.json).

## Long editing session

NuxtUI, 315,274 live nodes, 100,000 renames, 24 compactions:
14.310 s measured editing duration; final live heap 483,102,040 bytes
versus 405,599,160 at start, peak RSS 1,076,092 KiB including final
save/reopen. The materialized overlay ended at 1,696 entries. Save/reopen
completed successfully. Heap growth remains an optimization target;
this finite test is not a proof of stable memory over unlimited edits.
[Raw long editing results](raw/v016-open-longedit-20261215.log).

See [v0.1.16 verification](../releases/v0.1.16.md) for tests and limitations.
