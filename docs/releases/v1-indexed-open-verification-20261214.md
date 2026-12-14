# Indexed Open local verification — 2026-12-14

Tested implementation 8b7cfa3f1a6026ad561bc23d9ed84f3b92c32b9c,
source base 62344c4. MyServer Linux amd64, Go 1.27.4, GOMAXPROCS=4.
The bundled and required Material3/NuxtUI fixture hashes passed.
Complete CGO-disabled tests with required fixtures, vet, build and
module verify passed (247.50 s). Complete Linux amd64 Skia/Yoga native
tests with required fixtures passed (262.04 s). Focused codec/kiwi and
codec race tests including the new wire and hierarchy equivalence
tests passed (182.98 s). The preceding implementation had a complete
ordinary race pass; a new complete race pass is not claimed for this
changed source tree.

Measured full ordinary Open and rejected experiments are recorded in
[indexed wire and hierarchy](../performance/indexed-wire-and-hierarchy.md).
No schema or parser version changes. No GitHub Actions. No version
tag is asserted. Remaining absolute Open/RSS targets, advanced
independent authoring, complete current-tree race, native ARM64 and
official Figma editor acceptance remain outstanding.
