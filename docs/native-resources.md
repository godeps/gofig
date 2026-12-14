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
bottom-up. Container fill sizing, wrapping, RTL stack order, grid, baseline,
aspect constraints and min/max sizing are not supported by this subset.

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

Use `set-variables`, `set-bindings` and `set-component` for atomic edits.
These operations replace whole declaration objects. Invalid references or
cycles, nested definitions/instances, unsupported overrides and excessive
expansion are rejected. Resolved views are read-only and valid until the
next serialized edit. Modes, aliases, variants, nested instances and shared
style libraries are not implemented in this independent resource model.

Strict FIG export refuses resource declarations whose editability cannot
be preserved. An explicit allow-loss export materializes resolved layers
and values and reports each lost declaration; the native source remains
unchanged. It does not create true FIG component symbols/instances or variable
collections. Existing FIG-backed documents retain their original data.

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
does not establish official Figma acceptance. Strict independent import of
unsupported styled FIG remains rejected; use source-preserving mode instead.
Visual export of advanced typography is explicitly rejected pending
equivalent SVG/HTML/PDF handling.

The [node schema](gofig-node.schema.json) defines extension shapes. Graph,
reference, range and renderer validation also take place in the Go engine.
