# Design diagnostics

`diagnostics.AnalyzeNative` and `gofig analyze` return read-only structured
findings with stable node IDs. They check independently editable native
nodes and do not claim complete FIG visual validation.

```sh
gofig analyze --input poster.gofig --min-font-size 14 \
  --font /absolute/path/InterVariable.ttf
```

The current rules cover zero layer dimensions, children outside a frame,
images upscaled beyond source pixels, optional minimum text size, missing
font families and overflow under the bounded pure Go wrap policy. Bounds
and image warnings may be intentional design choices. Without explicitly
supplied fonts or when typography cannot be measured reliably, text
measurements are marked skipped. Imported FIG source nodes are skipped
rather than inferred from an incomplete projection. The report includes
checked/skipped counts and whether its bounded finding list was truncated.
