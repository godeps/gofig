# Generated FIG schema assets

`fig.kiwi` is the source schema from OpenPencil commit `05bd7c6b0329ffaca387240ba9a82dbdc26bdf0a`. `codec/default-schema.bin` is the validated binary schema embedded by the Go runtime. Regenerate it with `go generate ./codec` (Bun is a maintainer-only code-generation dependency; no TypeScript runtime is used by GoFIG).

`prepare/node-defaults.json` is a checked-in snapshot generated from the same upstream scene-graph revision. It is part of the prepared-scene compatibility contract. Update it only together with a pinned upstream node-defaults change and the corresponding fixture parity tests.
