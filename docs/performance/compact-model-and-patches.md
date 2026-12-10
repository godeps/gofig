# Compact editable FIG model and conservative dirty-region patches

## Baseline and scope

Baseline: v0.1.7 / 9f340c2. This iteration separates storage of editable
source-node summaries from the public Node value without changing the FIG
wire format, native GoFig format, or existing public Node fields.

## Compact full FIG model

- SDK: fig.OpenCompact / codec.OpenCompactDocument; CLI: --compact on
  query, tree, validate, apply, render with FIG input.
- This is full semantic node decoding plus structural validation, not the
  scoped lookup path. The original canvas/records/blobs remain available.
- Core summary: 392 bytes on the measured 64-bit Go ABI vs 960 bytes for
  the public Node. Text and sizing state are stored in optional groups;
  repeated stack layouts are interned using exact float-bit keys, including
  signed zero and NaN sentinels. Parallel decode batches reuse temporary
  Node storage only when the commit copies into compact summaries.
- The immutable source store has a sparse materialized overlay. Public
  Node reads return defensive copies without pinning source nodes. Internal
  algorithms requiring stable pointers materialize touched nodes. Deleted
  original nodes are masked with tombstones, and transactions clone the
  overlay while sharing immutable source state.
- Extensive internal access is still capable of materializing many nodes.
  This can reduce or erase the memory advantage in long sessions. Compact
  is opt-in, not the default; the 392-byte core excludes cold groups, raw
  source bytes, indexes, children and overlay overhead.

Four real fixtures (Slots, Gold Preview, Material3 and NuxtUI) passed
bit-sensitive per-node equivalence, original record/blob and hierarchy
checks. Public traversal pinned zero nodes. Tests also cover failed
transactions, actual text edits/add/delete, save and reopen, and real
Gold rename output. CLI full/compact edit outputs had identical SHA256.

### Complete file-backed Open A/B

Linux amd64 test host, Go 1.27.4, GOMAXPROCS=4, GOGC=100. Ten alternating
fresh processes per configuration, one warmup; same input file per pair.
GNU time peak RSS; latency is SDK Open, excluding CLI startup. The host is
shared. Compact still performs complete source semantic decoding.

| Fixture | v0.1.7 P50 ms | new default P50 ms | compact P50 ms | v0.1.7 peak RSS KiB | compact peak RSS KiB |
|---|---:|---:|---:|---:|---:|
| Slots | 4.43 | 4.80 | 4.68 | 5760 | 5760 |
| Material3 | 531.57 | 548.80 | 623.39 | 150720 | 112960 |
| NuxtUI | 2844.63 | 2788.84 | 2833.26 | 596480 | 473920 |

Peak RSS fell 25.1% and 20.5% on Material3 and NuxtUI relative to v0.1.7.
Material3 compact open latency increased about 17.3%; small-file and
relative tail no-regression claims are not established by these ten-sample
runs. Keep the normal model as the default.

## Dirty-region patch session

render.NewPatchSession(renderer) is an opt-in SDK for editor hosts that
retain the previous canvas. Feed a complete final render.Frame, then apply
the returned rectangle PNG as a pixel replacement (Src), not source-over.
The first frame or a fallback is a full replacement; unchanged frames
return no PNG. Reset after a dropped patch or invalidated destination.

Only flat, opaque, integer-aligned, axis-aligned solid rectangles on an
opaque background are eligible (no strokes, effects, masks, groups, text,
images, rounded corners or non-normal blending). Compare the complete
ordered draw-key sequence, conservatively union old and new changed bounds,
and redraw overlapping current shapes in source order. Any unsupported
frame, size/background/count change or dirty area over half the canvas
falls back to a complete redraw. The full input is validated. This is
partial raster/PNG delivery, not yet incremental FIG scene/layout
projection or a retained native display-list implementation.

The initial broader alpha/ellipse prototype failed the pixel oracle
(80 vs 78 on a channel). It was not retained. The narrow rectangle
implementation passed exact pixel comparison against full native redraw,
including overlaps, movement, recoloring, reorder, no-change, and
unsupported-scene fallback. A Draw-field coverage test requires explicit
review when the rendering structure changes.

### 5,000-rectangle synthetic rendering benchmark

1024x1024 viewport; actual native Skia renderer with PNG encoding;
one local color change per iteration. Three runs of 20 operations each.
Full PNG and dirty patch have different output scope; reconstructing
the full canvas was independently checked against full PNG pixel output.

| Operation | Median ns/op | Median B/op |
|---|---:|---:|
| Full PNG | 68197997 | 2580496 |
| Dirty replacement PNG | 1875546 | 339408 |

This is about 36.4x for the eligible patch workload, not a speedup claim
for complex Figma frames, full PNG delivery, or source projection.

## Reproduction

```sh
CGO_ENABLED=0 go build -pgo=off -trimpath -o /tmp/gofig ./cmd/gofig
go test ./codec -run '^TestCompact' -count=1
/tmp/gofig query --input sample.fig --id 1:36 --compact
CGO_ENABLED=0 go build -pgo=off -trimpath -o /tmp/openfile ./scripts/bench/openfile
GOMAXPROCS=4 GOGC=100 /usr/bin/time -f '%M' /tmp/openfile sample.fig compact
# In the pinned native environment with GOFIG_TEST_FONT set:
go test -tags gofig_native ./render -run '^TestPatch' -count=1
go test -tags gofig_native ./render -run '^$' -bench '^BenchmarkPatchSession$' -benchtime=20x -count=3 -benchmem
```

Raw results: raw/v018-*. Preserve the initial experimental measurements
and final sparse-overlay and whitelist results separately.

Remaining: full default-path RSS target, long-session compact overlay
growth, large/advanced edit and render workload characterization, general
dependency-aware dirty-region rendering (including text, alpha, effects
and transforms), packed block direct index, official Figma import, other
platform runtime testing and workflow authorization. Issue #5 remains open.

## Release verification

Final combined implementation 2e7e0b1: complete CGO_ENABLED=0 and Linux
amd64 gofig_native test suites passed, go vet and go mod verify passed.
Six pure CLI builds (Linux/macOS/Windows amd64/arm64) passed, and Linux
amd64 CLI executed. Gold Preview full/compact CLI rename, save and reopen
produced identical bytes (SHA256
3d3f2337ae43952ec4c76a7e1b221d22c54f5a71c3899f56e7e00f7c425cfdc4).
Non-Linux execution and general incremental rendering remain unverified.
