# gofig

**gofig** is an independent Go design engine for Figma `.fig` documents. It provides a reusable Go SDK, FIG codec, headless canvas, editing tools, preview preparation, rendering and a mutual-TLS remote canvas service.

- Go module: `github.com/godeps/gofig`
- CLI: `gofig`
- Converter: `gofig-converter`
- Native canvas service: `gofig-canvas`
- Runtime: Go 1.27.4 or newer

The project is an independent Go implementation derived in part from OpenPencil. It is not the official OpenPencil project. See [LICENSE](LICENSE), [NOTICE-KIWI.txt](NOTICE-KIWI.txt) and [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

## Capabilities

| Package | Responsibility |
| --- | --- |
| `fig` (module root) | Open, create, inspect and edit local FIG documents; write a new editable FIG. |
| `codec` / `codec/kiwi` | FIG archives, Kiwi schema decoding, layers, components, variables, assets and serialization. |
| `prepare` / `bundle` | Build and validate content-addressed prepared-design bundles, including compact and large-document variants. |
| `preview` / `render` | Build preview scenes, calculate layout and optionally rasterize with native Skia/Yoga. |
| `render/fontfallback` | Discover locally installed fonts and measure/draw CJK, Latin and numeric text with the same glyph fallback. No font redistribution. |
| `render/textshape` | Opt-in HarfBuzz shaping, bidi and outline rendering with explicit local fonts. |
| `render/textlayout` | Pure-Go policy-based text auto-wrap, font fit, height limits, semantic phrase protection and structured Agent candidates. |
| `operations` | Shared CLI and SDK batch operations with explicit asset resolution. |
| `render/raster` | Go software raster backend with bounded tiled updates and explicit feature limits. |
| `render/skia` | Named entry point for the existing native Skia renderer. |
| `render/pure` | Deprecated compatible alias of `render/raster`. |
| `diagnostics` | Read-only native design quality checks. |
| `design/scene` | Direct scene projection, including supported native layout, resources and typography. |
| `design/visualexport` | Bounded SVG, static HTML/CSS and vector PDF visual export. |
| `canvas` | Headless canvas sessions, editing tools, image export and mutual-TLS gRPC server. |
| `canvas/v1` / `canvas/wire` | Versioned remote client and wire protocol. |

The core SDK, FIG read/write, preparation and remote client work with `CGO_ENABLED=0`. Native raster rendering and layout are optional and use pinned Skia and Yoga libraries.

## Install

```sh
go get github.com/godeps/gofig@v0.2.0
```

## SDK example

```go
package main

import (
    "context"
    "os"

    fig "github.com/godeps/gofig"
)

func main() {
    ctx := context.Background()
    source, err := os.Open("input.fig")
    if err != nil { panic(err) }
    defer source.Close()
    info, err := source.Stat()
    if err != nil { panic(err) }

    doc, err := fig.Open(ctx, source, info.Size())
    if err != nil { panic(err) }
    id, err := fig.ParseID("1:36")
    if err != nil { panic(err) }
    if err := doc.SetText(ctx, id, "Updated title"); err != nil { panic(err) }

    output, err := os.Create("output.fig")
    if err != nil { panic(err) }
    defer output.Close()
    if err := doc.Write(ctx, output); err != nil { panic(err) }
}
```

A document must retain a stable, readable source for its lifetime. Operations on one document are serialized. Write to a new destination and publish it only after `Document.Write` succeeds.

## CLI

```sh
# Inspect pages and top-level layer counts.
go run ./cmd/gofig inspect --input input.fig

# Edit into a new file; never overwrite the source in place.
go run ./cmd/gofig set-text --input input.fig --id 1:36 --text 'New title' --output revised.fig

go run ./cmd/gofig rename --input input.fig --id 1:36 --name 'Hero title' --output renamed.fig

go run ./cmd/gofig resize --input input.fig --id 1:36 --width 640 --height 120 --output resized.fig

# Create a poster with an editable text layer and an image layer.
go run ./cmd/gofig compose --image photo.png --title 'Hello' --output poster.fig
```

### Render a FIG without native dependencies

The v0.2.0 CLI selects Raster in a pure Go build and Skia in a native build.
Use `capabilities` to read `defaultRenderBackend` and `availableRenderBackends`.
Successful render responses include the backend used. A specific request for
an unavailable backend fails before publishing a file.

From the repository root, try the bundled examples with a new output path.

```sh
CGO_ENABLED=0 go build -o bin/gofig ./cmd/gofig
bin/gofig capabilities
bin/gofig render --input testdata/fixtures/gold-preview.fig --id 0:1 \
  --width 1270 --height 760 --pixels-width 1270 --pixels-height 760 --output gold.png
bin/gofig render --input testdata/fixtures/slots.fig --id 13:14 \
  --width 1000 --height 1200 --pixels-width 1000 --pixels-height 1200 --output slots.png
```

Raster handles supported stack layouts, rounded and vector clips, inverse
clips, full ellipses under affine transforms, blur, drop shadows and erase
groups. Fractional axis-aligned previews use pixel snapping. See
[the renderer guide](docs/pure-renderer.md) for limits and
[the v0.2.0 release notes](docs/releases/v0.2.0.md) for runtime coverage.

For long editing sessions, call `doc.RecompactIfNeeded(ctx, 4096)` at an
idle point. The budget counts materialized entries. After the first
conversion to 128-row pages, sparse updates copy only touched pages.
Structural edits rebuild the index. After extensive edits to a file-backed
document, call `doc.RepackSource(ctx)` when idle to release obsolete
wire bytes. It needs temporary space for a second copy of live records.
Snapshots retain their original storage until released. See the
[measurements and limits](docs/performance/v030.md).

## Converter and prepared bundles

```sh
CGO_ENABLED=0 go build -o bin/gofig-converter ./cmd/gofig-converter
bin/gofig-converter --input /absolute/path/source.fig --output /absolute/path/empty-output-dir
```

The same prepared-review operation is available in the main distributed CLI:

```sh
gofig prepare --input input.fig --output review-directory --large
```

Use `--compact` for a compact first-page review bundle or `--large` for the separate large-document bundle protocol. The default output is the standard prepared bundle. The prepared-bundle schema identifiers and the `peek.canvas.v1` gRPC wire package are intentionally retained for compatibility with existing Peek deployments and stored artifacts; these are protocol names, not Go module dependencies.

## Native renderer and canvas service

The native backend is opt-in. It links the pinned Skia m145 and OpenPencil Yoga revision from `scripts/build-native.py`; the script verifies downloaded archives by SHA-256. With `--test-font`, it runs the native-tagged test suite across all packages. Linux amd64 and arm64 are supported by the current build script.

```sh
python3 scripts/build-native.py --test-font /absolute/path/InterVariable.ttf
python3 scripts/build-native.py --output bin/gofig-canvas
```

The server requires a font manifest and mutual-TLS credentials:

```sh
export GOFIG_CANVAS_TLS_CA=/etc/gofig/ca.pem
export GOFIG_CANVAS_TLS_CERT=/etc/gofig/server.pem
export GOFIG_CANVAS_TLS_KEY=/etc/gofig/server-key.pem
bin/gofig-canvas --addr 127.0.0.1:7443 --native-fonts /etc/gofig/fonts.json --temp-dir /var/tmp/gofig --max-concurrent 2
```

`canvas.NewNativeServer` and `canvas/v1` can also be embedded directly in another Go service. Each stream represents one isolated canvas session. The server enforces bounded deadlines, message sizes, concurrency, asset hashes and temporary-directory cleanup.

## Build modes

| Mode | Build | Includes |
| --- | --- | --- |
| Pure Go | `CGO_ENABLED=0 go build ./...` | FIG read/write, codec, scene preparation, bundle validation, CLI, converter and remote gRPC client. |
| Native | `CGO_ENABLED=1 go build -tags gofig_native ./...` with the pinned native flags | Skia rasterization, Yoga layout and the `gofig-canvas` service. |

Fonts are supplied by the host. gofig does not download fonts or silently install system fonts.

## Development and tests

```sh
gofmt -w .
go test ./...
go test -race ./...
CGO_ENABLED=0 go build ./...
```

Native pixel and canvas tests:

```sh
python3 scripts/build-native.py --test-font /absolute/path/InterVariable.ttf --race
```

Small test fixtures and licensed fonts are under `testdata/`. The two large parity inputs are supplied locally, not tracked by Git. See [test data](testdata/README.md) for the full-suite setup. No Git LFS is required.

## Compatibility and versioning

- Go module semver versions describe the public SDK/API.
- `parserVersion` describes prepared-scene semantics and changes only when prepared output semantics change.
- Existing prepared bundle schema IDs and the `peek.canvas.v1` service name are stable wire contracts. Do not rename them as part of a Go module release.
- Unknown FIG records and unsupported mutations must be preserved or rejected explicitly; never silently discard source data.

See [architecture](docs/architecture.md), [compatibility matrix](docs/compatibility.md), [release process](docs/release.md) and [v1 roadmap](docs/roadmap/v1.md). For new embedding APIs, see [operations](docs/operations.md), [Raster renderer](docs/pure-renderer.md) and [diagnostics](docs/diagnostics.md), and [native visual export](docs/visual-export.md).

## Pure-Go font fallback (v0.1.1)

`render/fontfallback` is a reusable, glyph-aware fallback catalog for applications
that render the prepared FIG drawing frame without the native Skia backend. It
handles mixed Chinese, English and numbers while preserving the source document,
can discover common installed open-source font families, and reads TTF/OTF and
TTC/OTC collections. It never downloads font files or silently drops unknown
glyphs. For formats, limitations, font provisioning and the license boundary,
see [Font fallback](render/fontfallback/README.md). Native Skia rendering still
uses the separately verified font manifest; no system font is automatically
injected into a production native canvas.

### Alibaba and installed font compatibility

The pure-Go font resolver now recognizes installed Alibaba PuHuiTi 3.0,
Alibaba Sans, five Alimama display families and DingTalk JinBuTi in addition
to Noto, Source Han, Inter, Roboto and other existing families. Use
gofig fonts for diagnostics and GOFIG_FONT_DIR for a private local font
directory. No Alibaba font assets are included or downloaded. Their free
commercial licenses are vendor-specific and not necessarily open-source
redistribution licenses. See render/fontfallback/README.md for details.

### Default Alibaba PuHuiTi 3.0 (operator-provisioned, v0.1.3)

When the **original Alibaba PuHuiTi 3.0** is installed, new FIGs created by
gofig compose default to the family's Regular/SemiBold/Bold faces; existing
FIG font declarations remain unchanged. The native canvas prefers the same
family when it is included in the separate verified font manifest, otherwise
falls back to its existing first configured font.

For a one-time install **directly from Alibaba's official font CDN onto your
own machine**, run the commands gofig fonts --install-alibaba and gofig fonts.
The first command installs original, unchanged 55 Regular / 75 SemiBold /
85 Bold TTF files under your private ~/.local/share/fonts/gofig/ directory.
It verifies pinned byte lengths, SHA-256 and the font's internal family.
For operator-managed directory use the --dir absolute path option and set
GOFIG_FONT_DIR to that directory for GoFIG and applications. An absent
font does not trigger runtime network downloads: the fallback stays
Noto Sans SC. Any unexpected official download fails closed.

**License boundary:** Alibaba PuHuiTi 3.0 is available for free commercial
use under the publisher's own legal statement, not under OFL, MIT or Apache.
The GoFIG source repo, Go module, binary releases and Docker images do not
contain the third-party font files. Run the installer only on machines
authorized for local font use; distributing fonts to third parties requires
permission from the rightsholder. The installer does not modify, subset,
repackage, mirror or sublicense fonts. See the official Alibaba Fonts
website https://www.alibabafonts.com/#/font and its legal statement
https://www.yuque.com/yiguang-wkqc2/puhuiti/nus9wiinq4aeiegy.

For native Skia deployment, keep the verified Inter and Noto Sans SC fallback
font files **alongside** the Alibaba family in the SHA-256-verified manifest.
The native editor still needs its Inter and Noto fallback chain for some
mixed-script text paths. With Alibaba as the preferred face and both fallbacks
available, the native FIG open → edit → PNG preview → finalize smoke passed
for English and mixed Chinese/Latin/numeral text. Do not use an Alibaba-only
manifest as a replacement for the existing native font configuration.


## Agent-aware text layout

GoFIG is the owner of text measurement, wrap/shrink constraints, font fallback and
native FIG text mutation. Applications such as Hobby and Peek decide which policy
to use; they should **not implement their own Unicode wrapping or font-width
measurement**.

The pure-Go `render/textlayout` package exports `Layout`, `Analyze`, and `Paint`.
`fig.Document.PlanText` uses the native text node's actual font and geometry;
`ApplyTextLayout` is an explicit option for persisting line breaks and
computed font size to editable FIG text.

Example (the font catalog is created once and reused):

```go
fonts, err := fontfallback.NewDefault()
if err != nil { return err }
options := textlayout.Constraints{
    Text: "316 不锈钢 · 24H 保温 · 一键开盖",
    FontFamily: fontfallback.DefaultFamily(),
    Width: 516, Height: 108, FontSize: 40, MinFontSize: 32,
    MaxLines: 2, BalanceLines: true,
    Policy: textlayout.WrapThenShrink,
}
candidates := textlayout.Analyze(fonts, options)
selected, err := textlayout.Layout(fonts, options)
// selected.Lines, .FontSize, .LineWidths, .Diagnostics are inspectable.
_ = candidates
_ = selected
_ = err
```

User and project choices belong in the host application; GoFIG remains deterministic.
`Paint` always clips to the editable text box. `ApplyTextLayout` modifies the
native text layer only when the application explicitly requests it; it does not
flatten text to an image. A font requested but absent from the host is reported
via diagnostics while real glyph coverage fallback continues. Complex bidi and
language-specific shaping may require the optional native renderer; this pure-Go
API does not claim to replace Skia for those scripts.

Official Alibaba font files are never bundled or redistributed by GoFIG. Font
installation is documented separately in `render/fontfallback/README.md`.

## Experimental Agent CLI and GoFig-native format (Issue #5)

Use `gofig capabilities`, `gofig schema`, `gofig create`, `gofig query`,
`gofig apply`, `gofig validate`, `gofig pack/unpack`, `gofig diff/merge`
and `gofig import/export` for local model-independent workflows.
`CGO_ENABLED=0 go build ./cmd/gofig` builds the pure Go CLI.
`python3 scripts/build-native.py --target cli` builds the Linux native
CLI when pinned native dependencies are available.
See [native format](docs/native-format.md), [Agent skill](skills/gofig/SKILL.md)
and [performance handbook](docs/performance/README.md), [performance evidence](docs/performance/issue5-perf3.md).
Native v1 is experimental. Source-preserving imports retain complex FIG
records and assets; arbitrary advanced-property editing, full performance
gates and official Figma verification are not complete.

## Scoped read-only lookup

When an Agent only needs a single node and does not need whole-document
semantic validation, use `gofig lookup --input document.fig --id 1:36`
or `gofig lookup --input project.gofig --id NATIVE_NODE_ID`.
The response includes a `validationScope` field. The normal `query`,
`validate` and editing paths remain full-document operations.

See [selective-read and renderer performance](docs/performance/selective-read.md)
for exact scope, benchmark reproduction and remaining limitations.

## Adaptive FIG editing and rectangle patches

Starting in v0.1.16, `fig.Open` uses compact source summaries and a sparse
edit overlay for documents with at least 16,384 source records. Small
documents retain expanded storage. Both paths fully decode and validate
all records and preserve editing semantics. Use `fig.OpenExpanded` for
workloads that traverse most layers, or `fig.OpenCompact` (CLI:
`gofig apply/query/render --compact`) to force compact storage at any size.
Low-level `codec.OpenDocument` retains expanded storage. See
[adaptive Open measurements](docs/performance/adaptive-open-20261215.md).
For native editor integrations,
`render.NewPatchSession` emits replacement PNG rectangles for supported
opaque aligned rectangles and falls back to full redraw otherwise.
See [measured scope and results](docs/performance/compact-model-and-patches.md).

## Optional long-session and incremental preview APIs

Compact editor hosts can call `RecompactIfNeeded` at a safe idle boundary
to release materialized summaries. `gofig pack --indexed-archive` writes
the opt-in V3 range-indexed archive. `Document.NewLayoutSession` reuses
proven local layout islands. `raster.NewTileSession` supports bounded
blur, drop shadow and erase groups with padded tile rendering.
`render.NewPixelDeltaSession` emits exact
changed pixels for complex frames after full rasterization. All retain
conservative fallbacks. See [performance and scope](docs/performance/long-session-and-incremental.md).


### Explicit FIG compatibility checks

`gofig validate --input input.fig` retains the ordinary static compatibility
check. Add `--large` to select the existing bounded large-scene admission
profile. In a Skia/Yoga native build, repeat `--font /path/to/font.ttf` to
check real drawing instructions for placements that require native rendering.
An optional `--id session:local` limits FIG validation to a selected root
and its dependencies. The response names the actual validation profile.
Pure Go builds reject native validation flags rather than silently accepting
drawing-dependent content.

```sh
gofig validate --input input.fig --large --font /path/to/local-font.ttf
```

SDK callers use `Document.CheckCompatibilityWithOptions` with
`fig.CompatibilityOptions{Large:true, Renderer:renderer}`. The caller owns
the optional native renderer. The ordinary API remains unchanged.
Prepared bundles are review-only, with their own size and semantic limits;
successful preparation is not a claim of native editing compatibility.
