---
name: gofig
description: Create, edit, query, validate, render and convert local editable GoFig or FIG designs using the GoFig CLI.
---

Use the local gofig executable. Never assume that a renderer or a commercial
image model is present: run `gofig capabilities` first. `gofig schema` returns
the batch JSON Schema. Generate images separately using the user's authorized
image provider, then supply explicit local asset paths to GoFig. Keep text
and shapes as editable layers. Prefer one batch per edit transaction.

```sh
gofig create --output poster.gofig --directory
gofig apply --input poster.gofig --ops edits.json --dry-run
gofig apply --input poster.gofig --ops edits.json --in-place
gofig query --input poster.gofig --type TEXT --revision
gofig pack --input poster.gofig --output delivery.gofig
gofig export --input delivery.gofig --output delivery.fig
```

Example edits.json:

```json
{"schemaVersion":1,"operations":[
  {"op":"add","ref":"frame","parent":"$page","type":"FRAME","name":"Poster","width":1080,"height":1080},
  {"op":"add","ref":"image","parent":"$frame","type":"RECTANGLE","width":1080,"height":1080,"image":"asset.png"},
  {"op":"add","ref":"title","parent":"$frame","type":"TEXT","text":"Editable headline","font":"Noto Sans SC","fontStyle":"Regular","fontSize":48,"x":64,"y":64,"width":952,"height":100,"color":{"r":1,"g":1,"b":1,"a":1}}
]}
```

A native build supports explicit viewport rendering:
`gofig render --input delivery.gofig --id NODE_ID --x 0 --y 0 --width 1080 --height 1080 --pixels-width 512 --pixels-height 512 --font /path/to/font.ttf --output preview.png`.
Inspect output, revise editable nodes, validate and export. The pure build
does not rasterize. Do not use --allow-loss without user approval for the
specific conversion; examine compatibility reports. Native v1 is experimental.
Do not overwrite input files by using the same output path. Only
`--in-place` is the supported journaled native directory update path.

For a read-only exact-ID lookup on an already understood project, use
`gofig lookup --input project.gofig --id NODE_ID` (also supports FIG).
Read the returned validationScope. It is deliberately narrower than query
or validate and never authorizes an edit on its own. For whole-document
assurance, full query, validation or apply must still be used.
