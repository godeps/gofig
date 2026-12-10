package main

import (
	"context"
	"errors"
	"io"
	"os"

	fig "github.com/godeps/gofig"
	"github.com/godeps/gofig/design"
)

// lookup explicitly opts into scoped, read-only validation. The normal query,
// validate and edit commands continue to materialize the complete document.
func lookupAgent(ctx context.Context, args []string, out, stderr io.Writer) error {
	f := commandFlags("lookup", stderr)
	input := f.String("input", "", "source FIG or GoFig")
	id := f.String("id", "", "exact node ID")
	if e := parseFlags(f, args); e != nil {
		return agentErr("invalid_arguments", e)
	}
	if *input == "" || *id == "" {
		return agentErr("invalid_arguments", errors.New("--input and --id are required"))
	}
	if nativePath(*input) {
		n, ok, e := design.LookupRecord(ctx, *input, *id)
		if e != nil {
			return e
		}
		if !ok {
			return agentErr("not_found", errors.New("node not found"))
		}
		return writeJSON(out, map[string]any{"schemaVersion": 1, "ok": true, "format": "gofig", "validationScope": "gofig-selected-record", "node": n})
	}
	target, e := fig.ParseID(*id)
	if e != nil {
		return agentErr("invalid_arguments", e)
	}
	src, e := os.Open(*input)
	if e != nil {
		return e
	}
	defer src.Close()
	info, e := src.Stat()
	if e != nil {
		return e
	}
	if !info.Mode().IsRegular() {
		return errors.New("input must be a regular FIG file")
	}
	n, count, ok, e := fig.LookupLayer(ctx, src, info.Size(), target)
	if e != nil {
		return e
	}
	if !ok {
		return agentErr("not_found", errors.New("node not found"))
	}
	return writeJSON(out, map[string]any{"schemaVersion": 1, "ok": true, "format": "fig", "validationScope": "fig-structure-and-selected-layer", "nodeCount": count, "node": summarize(n)})
}
