# GoFig contributor guidance

GoFig is a host-agnostic Go design engine. Keep model calls, credentials and
project authorization in the external host. Share existing codec and render
semantics rather than duplicating implementation. Do not silently discard
unknown FIG data or claim a visual screenshot is an editable design.
For native format work, distinguish experimental supported features,
explicit loss reports, and official Figma verification. Preserve source files
and use atomic publication or journaled in-place directory updates.
Run fixture-based tests and benchmark both small and large files. Report
actual results with commit, environment and input hash. Cross compilation is
not runtime verification. Do not close issue #5, merge as fully complete,
or publish a release claiming acceptance until all required gates are met.
