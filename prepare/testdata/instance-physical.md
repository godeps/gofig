# Ordinary FIG records parented to an instance

These synthetic archives use a FIG saved by the released TypeScript canvas
worker at e296133af90fbe953af0f622a144ded1bcdfe3fc. In the raw Kiwi message,
two existing rectangle records were reparented by `parentIndex`. Each instance
has a `symbolData.symbolID` with no overrides or slot fields. Both files retain
the original archive schema.

| Archive | SHA-256 |
| --- | --- |
| `instance-physical-known.fig` | `205e61d2d9db28cb5503c15c4a9228267387e60ebf7fe77f00c348018e806943` |
| `instance-physical-mixed.fig` | `fc211119962dacc931824f12c90f6c56e0d458a968758a9b90e6607fee0d1ffb` |

All source layer GUIDs below use session `1742024462`.

| Record | Local ID | Raw parent (local ID) | Placement and fill |
| --- | --- | --- | --- |
| Master (SYMBOL) | 3 | 2 | |
| Blue template | 4 | 3 | (11, 13), 31 × 27, #2050D0 |
| Placements | 5 | 2 | |
| Known with raw | 6 | 5 | References master 3 |
| Known control | 8 | 5 | References master 3 |
| Missing with raw | 10 | 5 | References absent GUID `404:909` |
| Missing control | 12 | 5 | References absent GUID `404:909` |
| Pink physical | 14 | 6 | (77, 51), 46 × 29, #ED2473 |
| Green physical | 15 | 10 | (83, 56), 41 × 23, #2ABC64 |

The known archive omits records 10, 12 and 15. The mixed archive contains all
four placements. An independent cold read of each archive by the released
worker exposed one blue template clone per known instance (`0:2`, `0:3`) and
zero children per missing instance. The raw pink and green GUIDs returned no
node and were absent from JSX and node search.

The executed worker SHA-256 was
`82e6b9bb08c3edb0a44e957ff9929217854efd4609a2fef596ac40d9343936d3`.
The standalone released TypeScript converter SHA-256 was
`4cee70889b37365d046a76af6bedb7d69d6d8aa8bad318d6d9022b327c50e4fd`.
Its bundles contain 9 scene nodes for the known archive and 11 for the
mixed archive, including the document root. Neither rectangle record appears
in the bundle's global node list. Both missing instances retain their
`404:909` reference and contribute one diagnostic each.

Go standard and staged large prepare produce the same node IDs, placement
children and missing-component diagnostic counts. The scoped native check
admits the known instances and the isolated placements whose master is missing.
The raw child is unavailable as a selection root.

Over mTLS, both workers rename, preview and finalize each selected
instance, then both workers reopen each output from disk. Each cold read
shows the renamed placement and the expected child count. The physical rectangle
is unavailable to reads, JSX, image export, edits and selection. The two
workers preserve the raw field bytes of every unedited record. An isolated instance with a missing
master keeps its own appearance and shows no derived children in either worker.
