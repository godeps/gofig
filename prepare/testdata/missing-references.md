# Missing component references

`material-missing-public.fig` contains five node records from the repository's
`testdata/fixtures/material3.fig` (SHA-256
`75c99e40a4a0e62db6e8f1127ef586369cc6737bd8c9f6369191ce7431f43519`).
The document, Snackbar frame, component and Inverse-button placement retain
their original record bytes. The test makes the source page visible and drops
unrelated records and image resources. Nine referenced Kiwi blobs retain
their original indices. The placement record's SHA-256 is
`49b871765ac6378f309be7b061983113a08cc13c52cbde1c975dd08aecde89f3`.

The published converter reports the archived 65 by 40 placement at (271, 4).
The published worker lays out the surrounding component and the empty button
at (16, 24), with zero width and height. Its whole-page review measures
770 by 486. A root-name override remains effective after a requested rename
is written to the placement and the file is reopened.

`nested-missing-components.fig` contains nine placements of a component with
one nested instance. Its original component reference, its own override and
its enclosing override independently select a blue component, a green
component or an absent reference. The containing page is public and the
masters are on a library page. The published worker retains the nested
placement's red fill if the final reference is absent. Selecting the green
component replaces the placement's name and displays its green child.

Three synthetic files exercise the same reference worker and converter.
In `dangling-layout-mask.fig` a missing component's record supplies a vector
mask and horizontal layout. Its blue sibling covers the upper-left 100 by 70
pixels of a 125 by 90 transparent frame. As a standalone record, it has an
empty instance override map. `dangling-retired-path.fig` has one missing
component and an unreachable property path, giving two diagnostics.
In `dangling-replaced-roots.fig`, two successive root swaps resolve to a live
component; the selection of the intermediate reference gives no diagnostic.
