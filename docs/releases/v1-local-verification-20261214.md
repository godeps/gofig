# MyServer verification — 2026-12-14

Source ffd50e204d274685ad83fce2adc9cb2d2df1c86d was tested and merged
with identical source tree as 2981fee384ca87c286667067ab2cc701b6aab558
(PR #16). Linux amd64, Go 1.27.4, GOMAXPROCS=4. All tests ran on MyServer;
no GitHub Actions workflow was pushed or run.

- Required Material3 and NuxtUI SHA256 checks passed.
- Complete CGO-disabled tests, vet, build, and module verification passed.
- Complete Linux amd64 Skia/Yoga native suite passed.
- Full ordinary race suite passed: every non-prepare package, and all
  168 prepare top-level tests in four disjoint groups of 42 with all
  subtests enabled. All five processes exited successfully. This does
  not establish native-tagged full race coverage.
- Six pure CLI candidate cross-builds passed. Linux amd64 ran native
  directory creation, variable mode edits, shaped PNG/SVG/HTML/PDF,
  indexed pack/lookup, strict FIG refusal and explicit-loss FIG export.
  Ghostscript rendered the PDF successfully. Other binaries were build-only.
- Independent Go consumer downloaded the merged commit pseudo-version
  v0.1.16-0.20261214081619-2981fee384ca without a local replacement.
  FIG rename/write/reopen and prepare (2 pages, 90 objects) passed.
  A localhost native mTLS canvas session saved/reopened editable text.
- 100,000 distinct NuxtUI renames passed in the opt-in compact model
  with an overlay budget of 4096 and 24 compactions; all edits verified
  after save/reopen. Heap growth and peak RSS are reported separately.
- The local race helper was compiled and its complete 168-test plan
  checked. Actual race tests ran using equivalent manual commands.

Local small synthetic workloads met their P95 targets. Full file-backed
SDK Open exceeded the relative 2x target on both large fixtures but not
the absolute 350/1500 ms targets or 30% RSS reduction target. See
[local performance](../performance/v1-local-open.md) and
[long-session results](../performance/long-session-and-incremental.md).

The maintainer selected MyServer-only execution. Unsupported native
component/variable FIG authoring, arbitrary complex effects/layout,
external editor acceptance and unavailable platform runtime coverage
remain explicitly scoped limitations. No v1.0.0 release is asserted
by these results; latest published release remains v0.1.15.
