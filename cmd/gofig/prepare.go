package main

import (
	"context"
	"errors"
	"io"
	"path/filepath"

	"github.com/godeps/gofig/prepare"
)

// prepareAgent exposes the existing, versioned prepared-review protocols
// in the distributed CLI. It never treats review conversion as native
// editing validation.
func prepareAgent(ctx context.Context, args []string, out, stderr io.Writer) error {
	f := commandFlags("prepare", stderr)
	input := f.String("input", "", "source FIG")
	output := f.String("output", "", "new or empty prepared-bundle directory")
	large := f.Bool("large", false, "use the bounded large-document review protocol")
	compact := f.Bool("compact", false, "use compact first-page review protocol")
	if err := parseFlags(f, args); err != nil {
		return agentErr("invalid_arguments", err)
	}
	if *input == "" || *output == "" || *large && *compact {
		return agentErr("invalid_arguments", errors.New("input and output are required; --large and --compact are exclusive"))
	}
	if nativePath(*input) {
		return agentErr("invalid_arguments", errors.New("prepare requires a FIG input"))
	}
	src, err := filepath.Abs(*input)
	if err != nil {
		return err
	}
	dest, err := filepath.Abs(*output)
	if err != nil {
		return err
	}
	run := prepare.Prepare
	if *large {
		run = prepare.PrepareLarge
	}
	if *compact {
		run = prepare.PrepareCompact
	}
	manifest, err := run(ctx, src, dest)
	if err != nil {
		if errors.Is(err, prepare.ErrLargeScene) {
			return agentErr("resource_limit", errors.New(err.Error()+"; use --large for the bounded large-review profile"))
		}
		if errors.Is(err, prepare.ErrUnsupported) {
			return agentErr("unsupported", err)
		}
		return err
	}
	return writeJSON(out, map[string]any{"schemaVersion": 1, "ok": true, "output": dest, "schema": manifest.Schema, "parserVersion": manifest.ParserVersion, "reviewOnly": manifest.ReviewOnly, "totalNodes": manifest.TotalNodes, "pages": len(manifest.Pages), "objects": len(manifest.Objects), "diagnostics": manifest.Diagnostics.Count})
}
