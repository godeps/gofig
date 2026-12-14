# Native and large FIG admission — MyServer, 2026-12-14

Implementation 5b08dcc, merged identical source tree 8d1c36e (PR #20).
The optional large admission and explicit native renderer are now available
to SDK consumers and the main CLI. Existing static checks remain unchanged.
The large profile uses the pre-existing bounded 1.2-million-scene-node
budget and staged projection, not unlimited memory or bypassed semantics.

## Local checks

Linux amd64, Go 1.27.4, GOMAXPROCS=4, pinned Skia/Yoga. Required Material3
and NuxtUI fixture hashes verified. Complete CGO-disabled tests, vet,
build, mod verify and Linux native tagged suite passed. The changed
prepare/CLI ordinary race selection passed. Native font-manifest-specific
tests requiring external manifests were not newly asserted as run.
No GitHub Actions. Six pure CLI architectures cross-built and SHA256
verified; actual CLI runs on Linux amd64 only.

Gold Preview (3,519 source nodes): prior and current pure/static check
correctly require a drawing checker for an instance text override.
With bundled test font files and actual native Skia/Yoga layout/drawing
checks, both ordinary and large native admission pass. An independent
Go module pinned to the implementation commit, GOWORK=off and without
replace, exercised both native SDK options successfully. The distributed
CLI generated the v2 review-only bundle with 38,326 scene nodes, 94
objects, two pages and zero diagnostics. Every object size and SHA256,
including gzip decoded payloads, was checked.

NuxtUI (315,274 source nodes): the former ordinary-budget rejection is
intentional. The explicit large-native-drawing profile passes complete
public-page admission with locally supplied fonts (bundled fixture
fonts, previously provisioned DM Sans and other local fonts, and
installed Noto Color Emoji). Runtime 473.44 s including CLI process
startup on the shared host. The first attempts without named DM Sans
and Emoji correctly failed, rather than silently substituting a face.
The standalone source layers 2082:4 and 1890:30690 also passed actual
native drawing admission with DM Sans. Source SHA256 unchanged.
This validates the existing native placement admission scope; it is
not a claim that every individual layer was rasterized or all native
component/variable authoring semantics can be independently exported.

## Outstanding v1 requirements

The original default complete Open latency and RSS goals remain unmet.
This change does not optimize those measurements. Independent advanced
native-to-FIG authoring, whole current-tree race, native Linux ARM64
execution and actual official Figma editor interoperability remain
unverified or incomplete. MyServer-only execution remains the maintainer
choice. Do not interpret the new large profile or review publication as
a v1 release or universal editing compatibility guarantee.

## Full local large-document evidence

Material3 full public-page large-native-drawing admission passed:
87,237 source nodes, 40.65 s with the same local font selection.
NuxtUI full native admission: 315,274 source nodes, 473.44 s.
Both source checksums remain unchanged. The native CLI used the new
admission implementation; final candidate tests verify the same
admission code.

The existing large review converter from the preceding main 1343dc9
(the projection/publication implementation is unchanged by #20)
completed NuxtUI on MyServer:

| Metric | Result |
| --- | ---: |
| Original bytes | 85,671,218 |
| Scene nodes | 1,046,509 |
| Page directories | 121 |
| Assets | 746 |
| Total objects | 3,697 |
| Stored object bytes | 1,939,352,215 |
| Decoded object bytes | 11,609,438,573 |
| Wall time | 1,038.59 s |
| Peak RSS | 2,944,572 KiB |
| Reported diagnostics | 91 |

The manifest was published successfully, with reviewOnly=true,
peek.prepared-design/v2 and peek-fig-review-go-2. A separate streaming
verification reread the original source hash and every object's stored
and decoded byte count and SHA256, checked unique paths/IDs and
bootstrap/page/asset references. All 3,697 objects passed. The converter
exit code and post-publication verifier exit code were both zero.
The diagnostics are retained; successful review conversion does not
mean zero-loss independent native authoring. Full large review creation
also remains a costly operation, distinct from SDK Open.

Raw logs in [performance/raw](../performance/raw/):
v1-nuxt-native-admission.log, v1-material-native-admission.log,
v1-nuxt-review-conversion.log, v1-nuxt-review-verified.log.
No design file, prepared object payload or font file is committed.
