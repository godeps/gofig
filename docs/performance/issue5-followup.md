# Issue #5 follow-up evidence — ec3c027

Baseline 09428f1; candidate ec3c0279c4b2bbcdecff3e20673dbe39d46869dc. Both CLI builds used CGO_ENABLED=0 and -trimpath; independent new processes, alternating A/B, GOMAXPROCS=4. Synthetic matrix pinned CPUs 76–79, large real fixture matrix 72–75; shared host, not an exclusive performance runner. The source record count is the size bucket criterion; Gold is a medium 3519-record document, not an XS/S document merely because the compressed file is small. RSS samples are separate GNU time invocations (KiB), 3 per version; they are exploratory medians, not a high-confidence peak-memory gate.

## CLI P95 (ms)

| Fixture | Samples/version | Inspect old → new | Rename/save old → new | Help old → new |
|---|---:|---:|---:|---:|
| slots.fig | 100 | 14.87 → 13.16 | 19.57 → 15.61 | 5.39 → 5.21 |
| gold-preview.fig | 100 | 131.03 → 76.54 | 312.65 → 276.09 | 5.45 → 5.58 |
| material3.fig | 20 | 1559.76 → 885.15 | 2901.14 → 2784.68 | 7.35 → 5.06 |
| layers-1.fig | 100 | 8.21 → 8.29 | 10.46 → 10.19 | 4.19 → 4.24 |
| layers-10.fig | 100 | 9.55 → 9.29 | 11.97 → 11.52 | 4.12 → 4.42 |
| layers-100.fig | 100 | 9.46 → 9.14 | 13.63 → 10.87 | 5.08 → 5.12 |
| layers-1000.fig | 100 | 19.31 → 13.34 | 24.38 → 22.40 | 4.03 → 3.91 |
| layers-10000.fig | 20 | 88.16 → 41.54 | 138.87 → 109.90 | 5.01 → 4.14 |
| layers-100000.fig | 20 | 818.01 → 343.42 | 1127.12 → 1046.47 | 3.99 → 4.05 |

## Full SDK Open, exploratory alternating 5 one-operation runs

| Fixture | Old median ms | New median ms | Old B/op | New B/op |
|---|---:|---:|---:|---:|
| slots | 5.03 | 4.78 | 1544888 | 1386512 |
| gold-preview | 98.73 | 92.47 | 20930128 | 13204744 |
| material3 | 1445.59 | 1344.32 | 277867496 | 270096728 |
| nuxtui | 6678.13 | 6281.04 | 1174789096 | 1160202680 |

## 100-edit transaction

20 alternating repetitions, 1000-layer synthetic FIG, same final node/page summaries: sequential CLI P50 2100.11 ms vs one batch P50 22.83 ms (92.0x); P95 2158.86 → 24.36 ms.
Same-process SDK baseline (100 direct edits + one write) vs new SDK transactional edits + one write, 20 alternating independent 1x runs, io.Discard: median 18.320 → 16.937 ms. Do not equate CLI speedup with SDK speedup.

## Source fidelity and regression

- Pure Go complete suite passed at ec3c027, including material3 and nuxtui source-preservation tests.
- Source reconstruction preserved all records, schema, message fields, chunks and archive member bytes on Slots (75), Gold Preview (3519), Material3 (87237), NuxtUI (315274). Gold rename changed exactly one original raw record; source-backed independent native additions and edit merge passed.
- Gold 1:36 rendered before/after FIG → GoFig → FIG with identical PNG SHA256 06eac46ac86b310ba2eb272cce16383437d580214735eda3e64abdb92c68b716 (512x256, same explicit viewport/fonts). This is GoFig/Skia parity, not official Figma UI verification.
- Six pure target builds and go vet passed; Linux amd64 run and native CLI build passed. Remaining OS/arch runtime tests not proven.
- Native canvas initially failed with wrong Inter-only test face and a legacy manifest missing Inter. With DejaVu Sans test face and an expanded local manifest the nine failed Canvas groups passed; missing Roboto/Noto Color Emoji/metrics font cases in Preview/Render also passed after adding the correct local font files. Full native suite with the complete 27-face manifest subsequently passed (exit 0; all packages, including canvas, preview, render and source round trips).
- Source font assets remain on the authorized machine; no font binaries or private real samples are copied into this report.

## Remaining acceptance gaps

Full FIG Open speed targets remain unmet (large real fixtures improved by single-digit percentages, not 2x). Save and memory targets must not be inferred from metadata-only inspect or from different operation scopes. Additional advanced native editable semantics and source record delete/reparent support are incomplete. Cross-platform runtime, Figma UI acceptance, and permission to publish the new Actions workflow remain unresolved. No main merge or release tag.

## Complete native test configuration

Final Linux amd64 native regression used DejaVu Sans for GOFIG_TEST_FONT and the 27-face test manifest for GOFIG_TEST_FONT_MANIFEST. Manifest SHA256: 298a92e32c7b0ddd0edeeaf55ac907ee3f4c33aac404994a58f0bee546f0d97d. Roboto variable faces are pinned Google Fonts Git blobs 5522a368d9072fd88c299916e61fcff369949061 and a122c13964daac37f1186a22603a5180d2dba5d6. Noto Color Emoji uses the installed local font, and OpenPencil Emoji Metrics uses the tracked test fixture. No font binaries are added.

Command: `CGO_ENABLED=1 go test -tags gofig_native -p 4 ./...` with the pinned native Skia/Yoga build environment. Both the complete native and complete pure Go runs returned exit 0.
