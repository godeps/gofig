# Raster preview backend

The optional `render/raster` package implements `render.PNGBackend` without
CGO. Both backends consume `render.Frame`; the CLI selects Skia when linked and Raster otherwise. The pure backend has approximate
geometry/text sampling and is not guaranteed to match Skia pixels.

```go
frame, err := doc.Preview(ctx, id, viewport)
if err != nil { return err }
backend := &raster.Renderer{Fonts: catalog}
png, err := backend.PNG(ctx, frame)
```

Pass an immutable fontfallback catalog for text, or nil for shapes-only
frames. The renderer never installs fonts. It validates the whole frame and
its own drawing allowlist before rasterization. It returns no PNG if an
unsupported visible feature, invalid resource or cancellation is detected.
The full-frame renderer supports opacity groups, rounded and path clips,
inverse clips, rotated full ellipses, independent corner radii, drop shadows,
blur and destination-out erasure. The blur approximates a Gaussian with
three separable box filters on premultiplied color. Large kernels and
shadows crossing viewport edges may differ from Skia. Inner and ring
shadows, arbitrary masks, partial ellipse arcs, angular/diamond gradients,
general blend modes and tiled images remain outside this subset. Unsupported
draws return an error before PNG publication. Tile updates use full-frame
rendering for the new effects and masks. Linear/radial gradients, nonzero vector paths and uniform solid
rectangular borders are supported within the bounded paint subset. Basic text uses the existing pure-Go wrap policy without silently
shrinking the source font. Advanced shaping is opt-in as described below.

```sh
gofig render --backend raster --input sample.fig --id 1:2 \
  --width 512 --height 512 --pixels-width 512 --pixels-height 512 \
  --output preview.png
```

Independent native .gofig sources now use direct scene projection;
compatibility-backed documents keep the FIG adapter. See [visual export](visual-export.md). Image assets are decoded once per frame by content hash, with
bounded per-image and total pixel budgets. There is no global decoded-image
cache. CLI `--backend auto` follows the build. Explicit `--backend skia` requires
a native build. `--shape-text` with auto selects Raster and requires font files.
Raster previews in the CLI enable pixel snapping. The SDK keeps strict
integer coordinates unless the host enables snapping.


## Tiled updates

`raster.NewTileSession(renderer, 128)` returns a bounded, serial session.
The first update contains a complete PNG; later updates contain replacement
tile rectangles, or a full fallback when the draw set is unsupported.
Apply all returned patches with source replacement, not source-over.
Call Reset after a lost patch. The fast path admits flat integer rectangles (including linear/radial gradients),
axis-aligned bitmaps, static-face and supported shaped text, rectangular
clips and isolated normal-opacity groups. Gradient keys cover all stops and
the matrix; integer tile offsets preserve layer-local sampling. Rounded shapes,
vector paths and strokes retain full fallback. Unsupported drawing falls back
to full rendering. See the
[benchmark and pixel verification](performance/direct-projection-and-tiles.md).


## Backend names and compatibility

The canonical software-renderer package is `render/raster`, and the native
entry point is `render/skia`. CLI names are `raster` and `skia`; legacy
`pure` and `native` spellings and the original `render/pure` package
remain compatible aliases. Existing `render.NewRenderer` is unchanged.

Raster defaults to exact integer-aligned geometry. An embedding host may
explicitly enable `raster.Renderer.PixelSnap` for fractional axis-aligned
preview coordinates. This rounds positions and dimensions without altering
the source; fractional scenes use full-render fallback in TileSession.
Static font weight/slant selection resolves real installed faces using font
metadata, then the nearest available face. Layout, measurement and drawing
use the same selection. The layout result reports missing requested styles;
font variation and advanced shaping require the explicit shaping catalog.

## Opt-in OpenType shaping

The `render/textshape` catalog opens explicitly supplied OpenType font files.
The Go HarfBuzz implementation shapes grapheme-aware script and bidi runs,
applies font features and bounded variation axes, wraps lines, and produces
positioned outlines. The same paragraph supplies measurement and raster
painting. It supports multiple styled spans, common horizontal/vertical
alignment and explicit line/letter/paragraph spacing in the admitted subset.
Unsupported decorations, truncation, paragraph indentation, named PostScript
selection, missing glyphs and color-only glyph rendering are not silently
approximated.

```go
catalog, err := textshape.Open("/path/to/InterVariable.ttf")
if err != nil { return err }
backend := &raster.Renderer{Shaping: catalog}
png, err := backend.PNG(ctx, frame)
```

CLI: add `--shape-text --font /absolute/path/font.ttf` to
`gofig render --backend raster`. No default font installation or backend
switch occurs. Raster's existing default text path is unchanged. Shaped
text can use the admitted tile path: coverage is computed in stable glyph-local
coordinates, then clipped to the tile. The cache accounts for rich spans,
font features/axes and shaping catalog identity. Tests compare reconstructed
pixels with full rendering after text, clip, opacity and font changes.
This subset has not established pixel parity with Skia's complex typography.
