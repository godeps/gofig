# Native visual export

GoFig's independent native source can be projected directly into the shared
rendering frame with `design/scene.Project`. The ordinary CLI uses this
path for independent native documents and retains the FIG adapter for
compatibility-backed input. Use `--projection fig` to select the previous
projection explicitly. `--projection direct` rejects source-backed input.

The direct model currently supports translated PAGE, FRAME, GROUP,
RECTANGLE, ELLIPSE, TEXT, closed-region VECTOR and original bitmap fills. Unknown extensions
(other than source-identity metadata and documented typed native extensions), unsupported font style names and
group fills are rejected rather than guessed. Skia is still the default
PNG renderer. Pure Go has a more limited draw subset.

## SVG, HTML and PDF

`design/visualexport.Write` and `gofig export --format` provide three
self-contained visual formats from an explicitly selected independent
native page or layer, with a specified page-coordinate viewport:

```sh
gofig export --format svg --input poster.gofig --id NATIVE_NODE_ID \
  --width 512 --height 512 --pixels-width 512 --pixels-height 512 \
  --font /absolute/path/InterVariable.ttf --output poster.svg

gofig export --format html --input poster.gofig --id NATIVE_NODE_ID \
  --width 512 --height 512 --output poster.html

gofig export --format pdf --input poster.gofig --id NATIVE_NODE_ID \
  --width 512 --height 512 --pixels-width 512 --pixels-height 512 \
  --font /absolute/path/InterVariable.ttf --output poster.pdf
```

Supply an explicit font catalog for visible text. The example without a font
is for a shapes/images-only selection.

- SVG emits independent vector shapes, text/tspan elements with measured
  line breaks and embedded original bitmap data. Browser font substitution
  can change pixels. Native layer IDs and names are retained on elements.
- HTML is static absolute-positioned CSS/DOM, not responsive layout or
  an arbitrary HTML/CSS importer. No scripts or remote assets are emitted;
  names, text and CSS family names are escaped, and a restrictive CSP is
  included. Original bitmap data is embedded.
- PDF is single-page vector output (one output pixel maps to one point).
  Shapes and simple text glyphs are paths; images are compressed XObjects
  with optional alpha masks. Text is outlined, **not searchable/selectable**,
  and no font file is embedded. Supply fonts authorized for this use.
  Actual Ghostscript rendering is tested for page dimensions, alpha,
  orientation and glyph visibility.

All three support uniform rounded solid rectangles, cover/contain/stretch/crop
bitmap placement, rectangular container clips and isolated normal-opacity
groups. SVG groups use clip paths; HTML uses positioned isolated groups
with CSS clipping; PDF uses isolated transparency Form XObjects and
balanced clipping operators. Group opacity applies to the composited
group, not separately to its children.

The supported independent vector and paint declarations emit real paths,
linear/radial gradients, multiple ordered fills and solid rectangular border
outlines. SVG uses native gradient definitions; HTML embeds inline SVG for
these advanced shapes. PDF uses axial/radial shadings and luminosity masks
for varying stop alpha, retaining even-odd and nonzero fills. None requires
a flattened image for these paths.

All three are bounded, read-only visual exports. They refuse source-backed
documents and unsupported text rather than flattening unknown semantics.
Basic visible text uses regular LTR measurement. For shaped text, pass
`visualexport.Options.Shaping` or use `--shape-text` with explicit
`--font` files, including any needed fallback faces. The same positioned
outlines as Raster are emitted as SVG paths (inline SVG in HTML) or PDF
vector paths. This retains supported rich span colors and glyph geometry;
outlined text is not an editable/searchable text representation. SVG/HTML
structure and determinism, and PDF rendering with Ghostscript, are tested.
Browser/Skia pixel parity is not established. Arbitrary advanced effects,
print color profiles and responsive conversion remain unsupported. Resolved
component/variable appearances can be rendered, but visual formats do
not preserve their authoring semantics. FIG export keeps its existing source-preserving
behavior and is still the default for `gofig export`.
