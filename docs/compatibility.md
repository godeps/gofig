# Compatibility matrix

The initial release targets the FIG operations and headless design tools consumed by Peek. It is not a claim of complete feature parity with every OpenPencil desktop, CLI, JavaScript evaluation or plugin API.

| Area | Scope |
| --- | --- |
| File codec | FIG archive, Kiwi records, source preservation, image assets and editable write-back. |
| Document model | Pages, layers, stable IDs, parent/child structure, components, instances, variables and styles. |
| Editing tools | Selection, query, text, paint, layout, JSX, layer mutation, component operations and image assets. |
| Preview/export | Prepared bundles, progressive page objects, PNG/JPEG/WebP rendering, layout and FigJam geometry. |
| Remote canvas | Bounded `Canvas/Edit` gRPC stream, chunked assets, tools, preview, finish, cancellation and mTLS. |

The parity suite includes Gold Preview, Material 3, slots, variable overrides, path text, FigJam and large-document fixtures. Unsupported operations must return explicit errors and preserve the original source. The full upstream desktop RPC, undo/history UX, full FIG PDF/SVG/HTML exports, JavaScript `eval` semantics and plugin API are outside the initial SDK contract until separately implemented and tested.


The independently editable native subset now has scoped SVG, static HTML/CSS
and vector PDF exports, with explicit limitations; this does not establish
arbitrary FIG visual export or format round-trip fidelity. See
[visual export](visual-export.md).

## Independent native layout

The native frame model supports horizontal and vertical stacks, fixed/hug
sizing, admitted leaf grow/stretch, fixed-child wrap and RTL, and explicit
grids with fixed/flexible/content tracks and spans. Independent layout
declarations are validated on edit and saved in native archives. The
supported subset authors real FIG stack and grid records and can be
strictly imported back, with derived geometry checked. Shared grid
measurement uses the same placement/sizing algorithm as source FIG.

Arbitrary constraint layout, advanced fill sizing on nested containers,
unsupported grid alignments, mixed complex paint/effect models and true
native-to-FIG component/variable authoring equivalence remain outside the
independent subset. The compatibility-backed route preserves original
source records rather than silently dropping those features. Official
editor import/edit/save is a separate, not-yet-verified check.


## FIG admission profiles

Ordinary static validation is conservative when a placement requires a real
font, layout or drawing check. The native-drawing profile supplies an
actual Skia/Yoga LayoutView placement checker using explicit local fonts.
Large admission uses the already defined 1.2-million-node scene budget
and disk-backed projection stage, with the same semantic and placement
checks as ordinary admission. It does not disable validation or convert
a drawing-dependent failure into a success. Source and per-object limits
remain in force. The distributed CLI exposes these profiles explicitly,
and its separate prepare command invokes the existing ordinary, large and
compact review bundle protocols. No prepared parser version changes.
