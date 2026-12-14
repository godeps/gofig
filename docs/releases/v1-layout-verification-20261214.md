# Local layout and decoder verification — 2026-12-14

This increment extends independent wrap, RTL and explicit grids, sharing
the FIG grid placement/sizing engine. Fixed-child wrapping and RTL agree
with Yoga in 192 systematic and 300 deterministic random cases. The
existing 97 single-line comparison cases also pass. Authored wrap and
grid records survive strict native/FIG round trips. Grid archive
revision, invalid edit rollback, direct/FIG raster pixel equivalence,
and a Linux CLI create/render/strict-export/import workflow pass.

The combined float traversal optimization preserves the complete
validated wire scan. The randomized scalar oracle checks offsets,
read counts and truncation/error behavior. Required Material3/NuxtUI
fixture checksums pass.

All execution ran on MyServer Linux amd64, Go 1.27.4, GOMAXPROCS=4.
No hosted Actions. Complete CGO-disabled suite, vet, build, module
verification and Linux amd64 native Skia/Yoga suite passed.
Focused ordinary race tests on the changed layout/codec paths passed.
The complete ordinary race suite was verified on the preceding source
tree (2981fee); a new complete race run on this changed tree is not
claimed. No ARM64 native or official-editor runtime verification
is claimed.

Twenty-round full SDK Open comparison and peak RSS evidence:
[Kiwi float scan](../performance/kiwi-float-scan.md).
Absolute performance goals and advanced independent authoring semantics
remain outstanding. This is not v1.0.0 acceptance or a release tag.
