# Native layout, resources and typography (experimental)

Independent GoFig documents support the following typed extensions. These
are authored records, not cached drawing output. All declarations participate
in the logical revision, transaction validation, history and merge. Existing
source-backed FIG records continue to use the compatibility adapter. The
extensions do not change the physical archive version.

## Auto layout

`gofig.layout/v1` stores a frame's horizontal or vertical stack, gap,
top/right/bottom/left padding, fixed or hug axes, main/cross alignment and
child absolute positioning. Leaf children support main-axis grow and
cross-axis stretch. Nested independent fixed/hug containers are evaluated
bottom-up. RTL is supported for the admitted single-line and wrapped
layouts. Wrapped stacks use a fixed main-axis size, fixed child dimensions,
crossGap and optional distributeLines (space between lines), with fixed or
content-sized cross axis. Wrapped flexible children, container fill sizing,
baseline alignment, aspect constraints and min/max sizing remain unsupported.

A layout may alternatively declare `grid` (instead of `stack`) on a FRAME.
Grid uses explicit columns and rows of FIXED, FLEX or HUG tracks, optional
intrinsic minimum on flexible tracks, row/column gaps, padding and optional
content-sized height. A child `cell` specifies one-based row/column anchors
(zero is automatic) and spans (zero or one means one). Children are aligned
to cell starts; leaf grow=1 fills the horizontal axis, stretch fills the
vertical axis. Text and nested container fill sizing are rejected. Grid
height hugging cannot use fractional rows. The pure Go
`codec.MeasureGridLayout` function shares the FIG engine's explicit placement,
track measurement and intrinsic sizing algorithm. It does not construct a FIG
document. The original declarations are retained in native data.
Strict authored FIG export/import checks saved grid positions and track
semantics; unsupported grid declarations require the compatibility-backed
path.

The CGO-free `render.MeasurePortableFlex` calculates the admitted subset.
`Document.ResolveLayout` exposes local derived geometry, and
`Document.ResolveNative` also evaluates resources before layout. Use
`SetNativeLayout(ctx, id, layout)` or the native-only `set-layout`
operation to replace the declaration. Authored coordinates remain unchanged.
The FIG adapter writes stack declarations and child sizing and checks strict
import against the actual stored geometry.

## Variables and component references

- `gofig.variables/v1`: page-owned named number, color and string values.
- `gofig.bindings/v1`: references to a page ID and variable name. Supported
  targets are fill, width, height, fontSize, text and gap, when applicable.
- `gofig.component/v1`: a FRAME component definition or an instance
  reference to a definition. Instances inherit content, dimensions and stack;
  the instance owns its placement and can override text, fill and visibility
  for source descendants. Virtual child IDs are deterministically derived
  from instance/source IDs. `NativeView.SourceID` resolves their source.

Use `set-variables`, `set-variable-modes`, `set-bindings` and
`set-component` for atomic edits. These operations replace whole declaration
objects. A variable can be a literal or an alias referencing a page and
variable name. Aliases resolve transitively across pages, with cycle and
depth checks. The optional `gofig.variable-modes/v1` declaration maps named
modes to literal overrides of existing base variables and selects the active
mode. Each override must match the base literal type. Inactive modes are
validated too. An empty selection uses the base values.

A component definition can declare named variants referring to other
definitions. Instances can select a variant; the resolved occurrence
inherits its source geometry and content. Nested instance references use
stable occurrence IDs; overrides address source descendants through a
slash-separated path of source IDs. Outer-instance overrides take precedence
over inner overrides without editing the definition. Unused overrides,
cyclic references and excessive expansion are rejected. Resolved views
remain read-only until the next serialized edit. This does not implement
arbitrary multi-property variant sets, per-instance variable-mode scopes,
nested physical component definitions or shared style libraries.

Strict FIG export refuses resource declarations whose editability cannot
be preserved. An explicit allow-loss export materializes resolved layers
and values and reports each lost declaration; the native source remains
unchanged. For the fixed literal subset, strict conversion preserves actual FIG
SYMBOL definitions and INSTANCE references, including nested references
and descendant text, solid-fill and visibility overrides. Definitions
retain shared content and instances retain editable reference paths.
The converter checks the stored instance bounds and rejects unknown
override fields. This path admits at most 256 declarations and 1024
overrides; component geometry must be fixed and root appearance must
be default. Rich-text overrides, variant sets, root overrides, and
layout-dependent instance overrides are not admitted by this path.
For page-owned literal variables, strict conversion authors FIG VARIABLE_SET
and VARIABLE records, base and sparse named modes, root mode selections,
and same-type local aliases across pages. Supported bindings are solid fill,
fixed width/height, font size, text and stack gap. The reserved FIG base mode
name is `__gofig_base__`. The independent authored fallback must match the
resolved literal; differing fallbacks (including those after a mode switch)
require an explicit lossy export or updating the fallback first. Bindings
combined with components, bound rich text, vector or image nodes, and
layout-dependent dimensions are not in this strict subset. Import admits
the recognized GoFig-authored record structure, not arbitrary external
collections, library assets, or scoped selections. Existing FIG-backed
documents retain their original data.

## Typography

`gofig.typography/v1` stores horizontal and vertical alignment, direction,
line height, letter/paragraph spacing, OpenType feature switches, variation
axes and rich text spans. Span ends are UTF-8 byte offsets covering the text
without splitting extended graphemes. Each span declares font family, size,
weight, optional italic, fill and optional spacing/features/axes.
Use `set-text-format` or `Document.SetTypography`. Invalid edits, including
text changes incompatible with existing spans, must fail validation.

Direct scenes emit the shared text draw representation. Skia remains
available; opt into `render/textshape` in Raster using explicit fonts
(see [Raster](pure-renderer.md)). FIG export authors inline styles with
UTF-16 offsets. Reopening an authored FIG verifies the style records but
does not establish official Figma acceptance. Strict independent import and re-export support the tested literal rich-text
subset, including UTF-16 span boundaries, solid span colors, weights,
explicit pixel metrics, variation axes and supported OpenType switches.
Unknown features, shared styles, complex paints, links and unsupported
source paragraph declarations remain rejected; use source-preserving mode
for those. SVG, HTML and PDF can export positioned glyph outlines using
an explicit shaping catalog; see [visual export](visual-export.md).

The [node schema](gofig-node.schema.json) defines extension shapes. Graph,
reference, range and renderer validation also take place in the Go engine.

## Editable vector networks and advanced paints

The independent model supports `VECTOR` records with the
`gofig.vector/v1` extension: a positive reference width/height, up to 2048
vertices and edges, closed connected loops (up to 64), relative cubic
handles, and an explicit NONZERO or EVENODD winding rule. Node resize scales
the network from its reference dimensions. All edges and vertices must be
used. Open networks, per-region/per-vertex overrides and arbitrary source
networks are not admitted independently. Source-backed documents preserve
the original records instead.

`gofig.paints/v1` stores up to 16 ordered literal fills, each with separate
visibility and optional opacity. The supported paint kinds are SOLID, LINEAR
and RADIAL. Gradient stops have strictly increasing normalized positions,
and the nonsingular 2x3 transform maps the normalized layer to gradient
coordinates. Uniform solid miter strokes on rectangles and frames support
inside, center and outside alignment. Stroke width, color and alignment
remain editable. Image/advanced paint combinations, angular/diamond
gradients, dashed and vector strokes, independent stroke widths and
effects are outside this authored subset.

Strict FIG import validates the canonical vector network and its derived
outline against the referenced source blobs. Unmapped network geometry
and paint declarations are reported; arbitrary source-backed editing is
not implied. The renderer consumes the same canonical paths. Raster admits
nonzero paths and the documented stroke/gradient subset; Skia and visual
exports admit even-odd paths as well. This is not a claim of pixel parity
between different rendering backends.
