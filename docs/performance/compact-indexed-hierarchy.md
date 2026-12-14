# Compact indexed hierarchy — 2026-12-14

MyServer, Linux amd64, Go 1.27.4, GOMAXPROCS=4, CPUs 20,22,24,26.
Compare ordinary editable Open at 375f6d4, explicit compact Open at the
same revision, and explicit compact Open with indexed hierarchy
implementation a93f588. Eight measured fresh processes per case after
one warmup, rotating three-case order, on the same fixture. These are
complete document opens, not read-only index scans.

| Fixture | Previous compact P50 | Indexed compact P50 | Ordinary P50 |
|---|---:|---:|---:|
| Material3 | 466.919 ms | 434.803 ms | 378.606 ms |
| NuxtUI | 2163.379 ms | 2080.413 ms | 2005.727 ms |

Peak RSS medians in KiB (previous compact / indexed compact / ordinary):
Material3 115840 / 116480 / 153600; NuxtUI 479040 / 481280 / 604160.
The indexed path is 6.9% and 3.8% faster than previous compact in these
measurements, with slightly higher peak RSS. It remains slower than
ordinary Open and is not enabled by default. No default-memory target
is claimed. The raw sample data is in
[compact-indexed-hierarchy-20261214.json](raw/compact-indexed-hierarchy-20261214.json).

The index stores parent rows once, places children into contiguous
ranges, sorts by the original positions (stable for ties), then checks
cycles and depth with bounded per-row state. Removed records, missing
parents and slot exclusions retain the existing behavior. Tested against
the previous compact hierarchy with 500 deterministic randomized inputs
and real Material3 and NuxtUI; full/compact equivalence and transactional
recompaction remain covered. The ordinary path has not been changed.

Fixtures: Material3 SHA256
75c99e40a4a0e62db6e8f1127ef586369cc6737bd8c9f6369191ce7431f43519,
NuxtUI SHA256
add13fd8037ea2d1c3df1e86a224425b0c11dfa093f102a60b9e122ac8ea4361.
