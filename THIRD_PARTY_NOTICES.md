# Third-party notices

- **OpenPencil**: GoFIG contains an independent Go implementation derived in part from OpenPencil source and design semantics. Copyright (c) 2026 Danila Poyarkov and OpenPencil contributors. MIT License; see [LICENSE](LICENSE). Upstream source baseline: `open-pencil/openpencil` commit `05bd7c6b0329ffaca387240ba9a82dbdc26bdf0a`.
- **Kiwi schema runtime**: adapted from Evan Wallace's Kiwi implementation, MIT License; see [NOTICE-KIWI.txt](NOTICE-KIWI.txt).
- **Skia**: native renderer links Skia static libraries from the pinned HumbleUI SkiaBuild release `m145-f2bc5d570a`. BSD 3-Clause license; see [LICENSES/Skia-BSD-3-Clause.txt](LICENSES/Skia-BSD-3-Clause.txt). The build script pins archive hashes.
- **Yoga**: native layout links the OpenPencil Yoga fork at commit `d96884e7105fdef998a64a89f1d3cf775eb38efd`. MIT License; see [LICENSES/Yoga-MIT.txt](LICENSES/Yoga-MIT.txt). The build script pins the source archive hash.
- **Fonts in testdata**: Inter, Caveat, Noto Naskh Arabic, Noto Sans Symbols and OpenPencilEmojiMetrics retain their upstream OFL license notices alongside the assets. They are test fixtures, not required runtime assets.
- **Go modules**: third-party Go dependencies and exact versions are recorded in `go.mod` and `go.sum`; each dependency retains its own license.

- **uniseg**: Unicode grapheme and line segmentation, v0.4.7, MIT License; see [LICENSES/Uniseg-MIT.txt](LICENSES/Uniseg-MIT.txt).

- **go-text/typesetting**: Go HarfBuzz shaping, OpenType and bidirectional
  text processing, v0.3.5, BSD-3-Clause or Unlicense;
  see [LICENSES/GoText-BSD-3-Clause-Unlicense.txt](LICENSES/GoText-BSD-3-Clause-Unlicense.txt).
