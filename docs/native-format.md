# GoFig native format v1 (experimental)

The GoFig semantic source is independent of a FIG archive. A directory and a
`.gofig` ZIP represent the same logical records. Do not commit both as
independent editable sources. The directory is the Git working format.

```text
poster.gofig/
  manifest.json
  nodes/ab/<32-lowercase-hex-node-id>.json
  assets/sha256/12/<64-lowercase-hex-sha256>
```

Manifest: formatVersion=1, dataVersion=1, documentId (random stable 128-bit
identity), requiredFeatures (empty for v1). Unknown required features or data
versions fail closed; fig-records/v1 is a supported compatibility feature. Pages are PAGE records with no parent; every other record
has a parent and nonnegative sibling order. Concurrent inserts with the same
order are sorted by stable ID. Identity is independent of paths and names.
Node records contain type/name/parent/order, local x/y/width/height, simple text
and typography, solid fill or image SHA256, and optional namespaced extensions.
Images are immutable original bytes, validated and content-addressed. New
native IDs use random UUID-derived hex; FIG import IDs are deterministic for
identical source bytes and source node identity. Source identity is also
recorded in figOrigin. Independently modified external FIG files do not yet
have a common native identity mapping.

Canonical output uses deterministic JSON and sorted ZIP members without
variable timestamps; the logical revision is independent of ZIP compression.
Files are bounded and verified; ZIP member paths, duplicates, unknown schema
members, cycles, missing assets, unsupported types and invalid values fail
explicitly. Native record schema is experimental and is not a promise of
complete Figma parity.

## Supported subset

PAGE, FRAME, GROUP, RECTANGLE, ELLIPSE, editable TEXT and closed-region VECTOR; translation/size,
solid colors, original image fills and basic typography, plus versioned native appearance. Native editing,
serialization and merge do not require a FIG intermediate file. FIG export creates a derived codec model in memory. Independent native
rendering now supports direct scene projection; compatibility-backed rendering
retains the FIG adapter. See [visual export](visual-export.md). The independent native subset does not directly model arbitrary
open or styled vector networks, complex effects, masks, arbitrary layout constraints, full component
semantics or opaque Kiwi provenance. The experimental independent resource,
stack and rich text subset is described in [native resources](native-resources.md). Strict independent-native import
refuses unknown schemas and any reported losses; `--allow-loss` is an explicit
opt-in and returns a compatibility report, including skipped data. It is not
a lossless round trip for complex real designs. Official Figma import
verification remains separate from GoFig reopening its own FIG output.

## Git and transactions

Store the directory, not the ZIP, in Git. Ignore `.gofig-state` and
`.gofig-txn/` (also for nested design directories). Git metadata is excluded
from canonical file contents. A fresh save never replaces an existing path.
`apply --in-place` requires a native directory: it checks the source logical
revision under an exclusive transaction directory, journals old/new bytes,
updates only changed records and verifies the resulting revision. A
generation marker detects a concurrent GoFig write across a read; interrupted
transactions block readers. External Git writes must not run concurrently
with GoFig. To recover after establishing that no writer is live:
`gofig recover --input poster.gofig --confirm-no-writer`.
The journal covers process interruption, not power-loss durability on all
filesystems. Runtime Windows/macOS journal behavior remains unverified.

Semantic three-way merge uses stable node IDs, individual fields, and an
atomic parent/order placement unit. The extension object is conservative
and atomic. Concurrent independent adds are retained; same-field edits and
delete/update conflict explicitly. A globally invalid merged graph is
rejected. Content-addressed assets are retained until a separate explicit GC
operation exists. A resolution JSON object maps `<nodeId>.<field>` to
`ours` or `theirs`. GoFig does not install Git config or automatically
commit/push. A real two-worktree Linux smoke test on 0a153be successfully merged independent name/text changes to the same node; each branch changed exactly one JSON record. The broader conflict matrix and runtime verification on other platforms remain outstanding.

## Source-preserving imports

Complex external FIG documents now default to a compatibility-backed native
document. The compatibility object in manifest.json names the required
fig-records/v1 feature and a content-addressed descriptor. Raw Kiwi records
are serialized in bounded length-prefixed chunks; the original schema,
top-level message skeleton, extra chunks and archive member bytes are stored
separately under extensions/fig/<prefix>/<sha256>. No complete FIG file is
embedded. The source chunks are immutable and verified by SHA256.

All live source records are projected with stable IDs. Unmapped kinds use
FIG_RECORD with original kind and identity in figOrigin. Native edits are
applied as overrides against the retained original records during export.
Supported source-backed operations include names, supported text, basic
geometry/solid or image fills, and adding independently editable native
layers. The codec checks derived geometry; unsafe source record deletion,
reparenting, complex property changes or unrepresented dependent layout
changes fail explicitly. New native layers use the same independent stable
IDs and may merge across branches. Existing FIG-only SDK/canvas advanced
editing remains available; this does not claim arbitrary advanced-property
editing in native format.

`gofig import --strict-native` requires the fully mapped subset.
`--allow-loss` is a separate explicit conversion mode and is not combined
with strict-native. Default compatibility mode retains source content,
not byte-identical original ZIP compression metadata. The native format
does not store a second editable FIG file.

Source preservation regression tests compare decoded schema, message
skeleton, every raw record, extra chunks and all archive members. Real
fixtures tested: Slots (75 source records), Gold Preview (3519), Material3
(87237), NuxtUI (315274). Official Figma UI import verification remains
a separate gate. See [manifest schema](gofig-manifest.schema.json) and
[node schema](gofig-node.schema.json); graph/reference/hash and edit-scope
validation are performed by the Go engine in addition to structural schema.


## Packed archive container version 2

Large single-file GoFig archives (at least 4,096 logical node records) use
bounded, sorted length-prefixed JSON blocks under node-blocks/ instead of
one ZIP member and compression stream per node. archive.json identifies
the physical container version (2), node encoding, record count and block
count. Each record is the same canonical JSON as in the Git directory,
prefixed with a little-endian uint32 byte length. Blocks contain complete
records and are limited to 4 MiB plus the length prefix. The manifest's
logical format/data versions and logical revision are unchanged.

The reader supports both legacy per-node archives and packed archives,
checks block lengths, exact counts, IDs, ZIP checksums and full graph
validation, and rejects mixed or unknown container versions. Small
documents retain the legacy path without block overhead. Git directory
storage still uses one record per file; pack/unpack does not change the
logical revision. For an older GoFig reader, use:
`gofig pack --input project.gofig --output legacy.gofig --legacy-archive`.

## Scoped record access

The Go SDK `design.LookupRecord` (directory or archive) and
`design.LookupArchiveRecord` (ReaderAt) return a selected native record
after checking format metadata, selected record fields and the applicable
read-consistency/entry boundaries. Directory reads use the existing confined
root and transaction-generation protocol. Legacy archives use their member
directory; packed v2 reads stream the bounded blocks and check their counts,
IDs and ZIP checksums, without inflating assets or compatibility fragments.

These are read-only operations. They do not verify unrelated nodes, all
references, the complete graph, or asset/source-fragment hashes. A successful
lookup must not be treated as a validated document revision. Use OpenPath,
Validate and the full transaction APIs for editing and export. Do not run
uncoordinated Git writes while reading the directory. No physical or logical
format version changes are required.

## Indexed archive V3 (opt-in)

`gofig pack --indexed-archive` writes range-indexed blocks with first/last
node IDs, record counts, byte lengths and SHA256 values. The range index
is sorted and validated; lookup reads the selected block, while full Open
checks every block and the graph. Unread blocks are not independently
proven by a scoped lookup. Digests are integrity checks, not signatures.
Logical Revision is unchanged; V1/V2 readers are still supported and the
default remains V2 for large archives.

## Native appearance

The optional `extensions["gofig.appearance/v1"]` object is a typed
independent-native record. Defaults are visible, fully opaque, square
corners, no clipping and centered cover image placement. The supported
fields are hidden, opacity, radius, clipContent, imageMode and crop.
Opacity is a subtree compositing group. ClipContent is limited to rectangular
FRAMEs; radius is limited to rectangular non-bitmap shapes. Image modes
include cover, contain, stretch and axis-aligned normalized crop. New
appearance changes are deliberately rejected for compatibility-backed
documents. FIG export and strict import preserve the admitted subset,
including normalized crops. Unknown or richer semantics still require the
source-preserving FIG path. Old engines preserve the extension but cannot
project it without reporting loss. The extension participates in logical
revision, diff, merge and history; it is not a new archive container version.

Use `Document.SetAppearance(id, appearance)` or the native-only
`set-appearance` operation. The operation replaces the appearance object,
not individual fields. Empty appearance restores defaults.
