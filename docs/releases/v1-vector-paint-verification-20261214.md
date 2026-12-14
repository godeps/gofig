# Independent vector and paint verification — 2026-12-14

Implementation: PR #22, tested commit
`0fa540ba861a8e6eb74597db10c444ee2febe5ad`, merged commit
`2866aaed0ffe742a002d448e595095ca86027039`. Their tree hashes are
identical (`43a349391409cb30b1ee03037fc9ee5e38594424`).
All commands executed locally on MyServer (Linux x86_64, Go 1.27.4,
GOMAXPROCS=4). No GitHub Actions. No module tag published.

## Authored subset and verification

- Closed-region editable vector networks with relative cubic handles,
  positive reference dimensions and bounded vertices, edges and loops.
- Ordered literal solid, linear and radial fills, independent fill visibility
  and opacity, and uniform miter rectangular borders with all three alignments.
- Strict native-to-FIG-to-native conversion for the supported authored
  subset; original canonical network/outline blobs checked before accepting
  an independently editable vector.
- Independent FIG and direct projections yield identical PNG bytes within
  each tested backend (pure Raster and Linux amd64 Skia). This is not a
  cross-renderer pixel equivalence claim.
- SVG/HTML/PDF export paths and gradients as vector geometry; actual
  Ghostscript verification covers varying-alpha linear gradient, outside
  stroke and even-odd hole pixels. No full-layer image substitute.
- Gradient rectangle tile reconstruction exactly matches full-frame Raster
  after editing stops, matrix, position and linear/radial kind. Rounded
  shapes, arbitrary paths and strokes keep full-frame fallback.

## Local test and distribution results

| Check | Result |
| --- | --- |
| Bundled and required large fixture SHA256 | Pass |
| Ordinary full Go suite, CGO=0, required large fixtures | Pass (260.68 s including vet/build/verify) |
| Linux amd64 native full suite, required large fixtures | Pass (272.06 s including build script) |
| Focused race suite on changed packages | Pass (30.46 s) |
| Complete ordinary race suite, required large fixtures | Pass: 31 other packages and 169 prepare top-level tests in six disjoint shards (988.96 s wall) |
| go vet ./..., go build ./..., go mod verify | Pass |
| Pure CLI build: Linux/macOS/Windows, amd64/arm64 | All six built; SHA256 checked |
| Actual Linux amd64 CLI author/validate/strict FIG round trip | Pass, 0 reported loss |
| Actual Linux amd64 CLI PNG, SVG, HTML, PDF | Pass |
| Separate module pinned to candidate, no local replace | Pass |
| Separate module real Gold Preview rename/save/reopen/prepare | Pass, 2 page directories, 90 objects |
| Separate module native mTLS session | Pass, 5 editable nodes, 2300 preview bytes |

The full ordinary race run executed every enumerated prepare test once and
all remaining Go packages. All seven subprocess exit codes were zero;
all 169 named prepare tests have explicit PASS lines. The exact plan and
results are stored in performance/raw/v1-vector-paint-race-{plan,results}.json.
This does not imply native-tagged race coverage.

External-module verification initially hit module checksum proxy timeouts.
It succeeded after using the repository's recorded dependency checksums;
checksum verification was not disabled. The separate smoke used the
published commit pseudo-version, not a version tag. Its original test-only
certificate files were unavailable; newly generated localhost test
certificates passed. No production certificates were changed.

## Gradient edit measurements

Synthetic 1024 x 1024 frame, 400 gradient rectangles, 3 stops each,
128px replacement tiles, one changed middle stop per edit. 5 warm-up
iterations, 30 measured paired iterations; complete PNG vs tile PNG
encoding included. Other race tests were active on the shared host.
Percentiles are the ordered upper-middle sample (P50) and nearest rank
(P95). No dedicated isolated-run claim.

| Metric | Full PNG | Local tile PNG |
| --- | ---: | ---: |
| P50 | 144.341 ms | 11.015 ms |
| P95 | 173.639 ms | 16.466 ms |
| Mean encoded bytes | 27,865 | 6,253 |

P50 elapsed time reduced by 92.37% in this workload. Local P95 is
16.466 ms, slightly above the 16 ms challenge target in this run.
The exact-pixel oracle is TestGradientTileParity. The raw sample report and
standalone source are in performance/raw/v1-gradient-tile-ab.txt and
performance/raw/v1-gradient-tile-ab.go.txt (run the latter as a Go source
file from the repository root). The source is deliberately not part of
the default Go package tree.

## Remaining release requirements

The latest published release remains v0.1.15. This increment is not
v1.0.0 acceptance. Absolute ordinary editable Open targets (350 ms for
Material3, 1.5 s for NuxtUI) and default peak RSS reduction remain unmet in
the last recorded large-file measurements. This change does not rerun or
claim improvements to those measurements. Arbitrary advanced effects,
vector stroke geometry and source authoring equivalence remain outside
the independent subset. Native Linux ARM64 and actual official Figma
open/edit/save verification were not performed; MyServer is x86_64.
Cross compilation is not runtime evidence. No prepared-bundle parser
version change was made.
