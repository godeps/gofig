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
