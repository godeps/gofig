# Raster preview backend

The optional `render/raster` package implements `render.PNGBackend` without
CGO. Both backends consume `render.Frame`; native Skia remains the default
for CLI rendering and professional output. The pure backend has approximate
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
Normal-opacity groups and rectangular clips are supported; unsupported
effects, masks, gradients, rotations of non-path shapes, rich text,
non-normal blend modes and tile sampling must use native or be reported
explicitly. Basic text uses the existing pure-Go wrap policy without silently
shrinking the source font. Professional shaping is not supported.

```sh
gofig render --backend raster --input sample.fig --id 1:2 \
  --width 512 --height 512 --pixels-width 512 --pixels-height 512 \
  --output preview.png
```

Independent native .gofig sources now use direct scene projection;
compatibility-backed documents keep the FIG adapter. See [visual export](visual-export.md). Image assets are decoded once per frame by content hash, with
bounded per-image and total pixel budgets. There is no global decoded-image
cache. The CLI's default remains native; callers must opt into this subset.


## Tiled updates

`raster.NewTileSession(renderer, 128)` returns a bounded, serial session.
The first update contains a complete PNG; later updates contain replacement
tile rectangles, or a full fallback when the draw set is unsupported.
Apply all returned patches with source replacement, not source-over.
Call Reset after a lost patch. The fast path admits flat integer rectangles,
axis-aligned bitmaps and static-face text only. See the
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
font variation and professional shaping remain outside the software subset.
