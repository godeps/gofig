# Native visual export

GoFig's independent native source can be projected directly into the shared
rendering frame with `design/scene.Project`. The ordinary CLI uses this
path for independent native documents and retains the FIG adapter for
compatibility-backed input. Use `--projection fig` to select the previous
projection explicitly. `--projection direct` rejects source-backed input.

The direct model currently supports translated PAGE, FRAME, GROUP,
RECTANGLE, ELLIPSE, TEXT and original bitmap fills. Unknown extensions
(other than source-identity metadata and the typed appearance extension), unsupported font style names and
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

All three support uniform rounded solid rectangles and cover/contain/stretch/crop bitmap placement. Group opacity and container clipping are currently rejected explicitly in vector/DOM/PDF export, while PNG projection supports them.

All three are bounded, read-only visual exports. They refuse source-backed
documents and unsupported text rather than flattening unknown semantics.
Visible text currently uses regular LTR basic measurement, not complete
shaping, rich typography or browser/Skia pixel parity. Advanced effects,
component/variable semantics, print color profiles and responsive conversion
remain outside this version. FIG export keeps its existing source-preserving
behavior and is still the default for `gofig export`.
