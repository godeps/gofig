# Font fallback for GoFIG pure-Go previews

This package is for **small, static pure-Go previews**. Its explicit coverage test (`sfnt.GlyphIndex`) prevents a CJK face from painting `.notdef` squares for ASCII digits/English text. It keeps combining marks with their base and groups adjacent characters sharing the same face to retain the font's ordinary kerning. Missing Unicode glyphs return `ErrMissingGlyph` instead of silently disappearing. The source FIG and its original text are not changed.

```go
catalog, err := fontfallback.NewDefault() // installed files + embedded Go Regular
if err != nil { return err }
err = catalog.DrawLine(image, "精确对话稿5def94 ORIENTAL STUDIO", fixed.P(12, 110), 42, color.Black, "Inter")
```

`NewDefault(explicitAbsolutePaths...)` discovers locally installed font files deterministically under the standard system font directories on Linux/macOS/Windows; `Open(explicitFiles...)` uses exactly the requested files (mandatory). For custom directories call `fontfallback.Discover(roots...)` and then `Open`. Diagnostics: `Catalog.Faces`, `Catalog.Missing`, `OpenSourceFamilies`. The same catalog can be used concurrently and reused across previews. Configured paths are absolute, font size and loaded face count are bounded, and no system command or network request is made.

| Family (installed locally) | Typical coverage |
|---|---|
| Noto Sans SC/TC/JP/KR, Noto Sans CJK, Source Han Sans, LXGW WenKai, Sarasa Gothic, WenQuanYi | CJK |
| Installed Hiragino Sans GB, STHeiti, PingFang, Microsoft YaHei, SimHei, SimSun | Platform CJK fallback, subject to local licensing |
| Noto Serif CJK, Source Han Serif, Noto Serif | Serif/CJK |
| Noto Naskh Arabic, Noto Sans Devanagari | Other scripts; complex-script shaping **not** guaranteed by this previewer |
| Inter, Roboto, Open Sans, Source Sans 3, IBM Plex Sans, DejaVu Sans, Liberation Sans | Latin and general-purpose |
| Lato, Montserrat, Poppins, Ubuntu, JetBrains Mono, Fira Sans, Cascadia Code | Latin/UI/code |
| Go Regular | Embedded Latin fallback when no installed face covers the character |

Formats: **TTF, OTF, TTC, OTC** (OpenType collection faces parsed individually). Variable font files can be read, but custom variation axes are not selected by this pure-Go renderer; use native Skia for exact variable-axis reproduction. The `.woff`/`.woff2` web formats are not SFNT installable files and are not scanned. Color emoji, grapheme shaping for complex scripts, bidirectional text layout, full FIG transformations/masks/effects, and high-fidelity Figma typography require the separate native Skia/Yoga rendering path. Font discovery does not install missing fonts or claim they are present on a given host.

**Licenses:** GoFIG does **not** bundle or redistribute any of the named third-party fonts. Deployment owners must provision the needed font files and comply with each font's license if they distribute them. Many families are available under SIL OFL 1.1, but inspect each selected font/version. See [Noto](https://github.com/notofonts/noto-fonts), [Source Han Sans](https://github.com/adobe-fonts/source-han-sans), [LXGW WenKai](https://github.com/lxgw/LxgwWenKai) and [Inter](https://github.com/rsms/inter). Go Regular is inherited from Go's `golang.org/x/image` package.

Tests cover mixed-script rendering, source glyph coverage, missing glyph errors, family priority, installed-font discovery, deterministic ordering, and resource bounds. Run: `go test ./render/fontfallback` (also with `CGO_ENABLED=0`).

## Alibaba / Alimama / DingTalk presets

GoFIG's default font discovery recognizes a locally installed Alibaba
PuHuiTi 3.0 (Chinese/Latin UI), Alibaba Sans (Latin), Alimama ShuHeiTi,
FangYuanTi, DongFangDaKai, DaoLiTi and LingDongTi (promotional headings),
and DingTalk JinBuTi. English and Chinese family aliases are accepted;
the stored FIG font family and text remain unchanged. If a face is missing,
the preview selects another available glyph-covering font, not tofu boxes.
Ordinary UI faces take priority over decorative faces for body text.

**Installation is operator-controlled**: download original, unmodified fonts
from https://www.alibabafonts.com/ via an official channel, review the license
for each specific family and release, and install TTF/OTF/TTC/OTC on the host.
GoFIG does not bundle, download or redistribute third-party fonts. A free
commercial-use license is not necessarily a SIL OFL or other open-source font
license. Do not mirror or republish font binaries without specific permission.

By default system font locations are searched. Set GOFIG_FONT_DIR to an
absolute, operator-managed directory, such as /opt/design-fonts, to discover
extra licensed local files. The gofig fonts command returns the supported
families plus the actual installed state; this is a local diagnostic, not
a network installer.

For professional native Skia rendering, fonts still require inclusion in
the SHA-256-verified canvas-fonts.json manifest. This new family registry
does not bypass native font verification, alter old FIGs, or claim support
for untested variable axes. fontfallback.AlibabaFontPresets() provides a
deep-copy list suitable for UI and agent font pickers.
