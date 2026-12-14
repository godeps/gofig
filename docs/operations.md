# Shared editing operations

The version 1 operation schema is embedded in `operations.Schema()`.
`operations.Names()` and `operations.Validate` expose the CLI protocol.
The schema source now lives in `operations/operations.schema.json`.

```go
result, err := operations.ApplyFIG(ctx, doc, ops, operations.Options{
    DefaultFont: func() string { return "Inter" },
    LoadImage: func(ctx context.Context, ref string) ([]byte, error) {
        return hostAssetResolver(ctx, ref)
    },
})
```

`ApplyNative` uses the same operation type with a native document. The
library does not read asset paths or call model services; references are
resolved by the host. Both operations enforce batch and asset budgets,
validate parameters, preserve stable temporary references within the batch
and roll back failed mutations. A successful in-memory edit is not a file
publication; callers must write to a fresh destination and verify it.
The CLI handles file revision checks and atomic file publication.

For independent native documents, `design.Document.EditWithChanges` returns
a reversible `ChangeSet`. The caller can undo or reapply it only at the
matching logical revision. This is opt-in and performs full validation and
revision computation. It does not replace a persistent history store.

## Canvas and native appearance

Canvas literal rename, text content, typography and solid fill mutations
use the same validated operation dispatch through `ApplyCodecDraft`, inside
the Canvas permission/transaction/reflow boundary. Advanced instance,
Markdown, layout and structural editing retain their specific paths.

Independent native documents support `set-appearance` with an explicit
replacement appearance object; native `add` accepts the same optional
object. FIG batches and compatibility-backed native documents reject it.
See [native appearance](native-format.md#native-appearance).

## Bounded editing history

`design.NewHistory` records reversible native changes, enforces both entry
and canonical-payload byte limits, checks exact revisions, and supports
`Edit`, `DryRun`, `Undo`, `Redo`, and `Reset`. The document owner must
serialize access. A candidate exceeding the budget is rejected before
commit; an external edit requires explicit reset. This is in-memory history,
not persistent revision storage or a full FIG history engine.

## Independent native resources

The following native-only operations replace whole typed declarations:
`set-layout`, `set-variables`, `set-variable-modes`, `set-bindings`,
`set-component` and `set-text-format`. Their values are respectively
`layout`, `variables`, `variableModes`, `bindings`, `component`
and `typography`. The same optional fields are
accepted by native `add`. FIG and source-backed native editing retain their
existing supported scope. Batch validation checks resulting references,
layout, overrides and text ranges before commit. See
[native resources](native-resources.md) and the embedded schema.

## Vector and paint editing

Independent native `add` accepts `vector` for a VECTOR record and
`paints` for advanced fill/stroke declarations. `set-vector` and
`set-paints` replace the corresponding complete declarations atomically.
A nonempty advanced fill list replaces the legacy solid fill; `add`
rejects supplying both. Stroke-only edits preserve the legacy solid fill.
`set-fill` clears the advanced fill list and keeps any supported stroke.
Clear advanced paints before replacing a bitmap. FIG and source-backed
native batches reject these independent-model operations.
