# Direct native scenes and tiled pure previews

Scope: independently editable GoFig native documents; imported
compatibility-backed documents keep the original FIG adapter. Direct scenes
validate the same native source, retain node IDs and paint sibling order,
and emit the shared rendering frame without creating a codec document.
The original FIG projection remains selectable with `--projection fig`.

## Measured projection

Linux amd64, Intel Xeon E5-2673 v4, Go 1.27.4, GOMAXPROCS=4. A synthetic
1,000-rectangle document, five 300 ms benchmark runs per implementation.
Both paths validate the same source and produce 1,000 draws. The direct
index is warmed. The old path creates and projects a derived FIG model.

| Median | FIG projection | Direct projection |
| --- | ---: | ---: |
| ns/op | 94,862,639 | 3,648,812 |
| B/op | 11,842,512 | 2,188,643 |
| allocs/op | 67,343 | 1,024 |

This is about 26x faster and 81.5% less allocation volume for the measured
scene projection, not full file open, image encoding or process RSS.
A mixed authored scene containing nested containers, alpha, ellipse,
bitmap and text passed exact PNG equality in both the pure Go and Skia
backends, including selected-subtree pure rendering. Other complex
semantics are not included in this comparison.

## Pure Go tiled updates

`pure.TileSession` is an opt-in, serial producer of PNG replacement tiles.
It retains bounded immutable keys, identifies changed old/new bounds, and
rasterizes affected tiles with intersecting draws in source order. The
client retains its previous canvas and applies all tile payloads with
source replacement. Lost delivery requires Reset. A first frame, dimension,
background or font change, widely dirty frame, draw count change or
unsupported complex drawing uses a full redraw. Complex curves, arbitrary
paths, effects, masks and nested groups are outside the tile fast path.

The admitted subset is flat integer-aligned rectangles, axis-aligned
image placement and regular text. Tests reconstructed identical pixels
against full same-backend PNGs after text edits/moves, image replacement,
alpha edits, transparent background and full fallback. The implementation
checks image decode budgets across the whole frame, not only dirty tiles.

On the same host, a synthetic 1024x1024 frame with 5,000 rectangles and
one changed color per operation, 128px tiles, five 300ms runs each:

| Median | Full PNG | Tile PNG |
| --- | ---: | ---: |
| ns/op | 46,726,881 | 14,019,469 |
| B/op | 5,448,357 | 2,268,186 |
| allocs/op | 10,032 | 225 |

About 70.0% less elapsed time in this workload. Full and tile outputs have
different scope; the equality oracle reconstructs the entire frame.
The initial implementation had unnecessary draw admission allocations.
Changing the zero-field whitelist check to reflect.Value.IsZero preserves
strict zero-field semantics while avoiding boxed DeepEqual allocations.
The initial and final measurements are retained in raw/v013-*.
No general complex-scene raster speedup or P95 claim is made.

```sh
GOMAXPROCS=4 CGO_ENABLED=0 go test ./design/scene -run '^$' \
  -bench '^BenchmarkNative(Direct|FIG)Projection$' -benchtime=300ms -count=5 -benchmem
GOMAXPROCS=4 CGO_ENABLED=0 go test ./render/pure -run '^$' \
  -bench '^BenchmarkPure(Full|Tile)Raster$' -benchtime=300ms -count=5 -benchmem
```

## Grouped Raster updates (v0.1.15 candidate)

Linux amd64, Intel Xeon E5-2673 v4, Go 1.27.4, CGO disabled,
GOMAXPROCS=4. Synthetic 1024x1024 scene: 64 rectangular clips, 64 isolated
normal-opacity groups, 4096 integer rectangular leaves. Each timed edit
changes one leaf's fill and encodes either a complete PNG or one 128x128
replacement tile. Initial rendering is excluded. Three runs, 300ms
benchmark time, with other test workloads active on the host.

| Metric | Full | Tile |
| --- | ---: | ---: |
| Mean ns/op, median of three benchmark runs | 94,527,611 | 13,322,322 |
| B/op (median) | 9,630,008 | 2,731,296 |
| allocs/op | 8,418 | 244 |

Individual full ns/op: 73,051,789; 101,201,334; 94,527,611.
Individual tile ns/op: 13,087,420; 13,396,802; 13,322,322.
Median of run means is 85.9% lower for this admitted synthetic scene.
Allocation bytes/op are about 71.6% lower. This is not an end-to-end
large-FIG latency distribution or peak RSS result.

Reproduce:

```sh
CGO_ENABLED=0 GOMAXPROCS=4 go test ./render/raster -run '^$' \
  -bench 'BenchmarkGrouped(Full|Tile)Raster$' -benchtime=300ms -count=3 -benchmem
```

`TestTileNestedGroupsParity` compares every reconstructed pixel with a
full render after leaf, group alpha, clip, bitmap and position edits.
Rounded geometry falls back to full rendering in this path. Shaped text,
masks, arbitrary paths/effects and non-normal blend modes are not covered.
