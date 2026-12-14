package main

import (
	"context"
	"errors"
	"io"
	"math"

	"github.com/godeps/gofig/design"
	"github.com/godeps/gofig/diagnostics"
	"github.com/godeps/gofig/render/fontfallback"
)

func analyzeAgent(ctx context.Context, args []string, out, stderr io.Writer) error {
	f := commandFlags("analyze", stderr)
	input := f.String("input", "", "native GoFig document")
	minSize := f.Float64("min-font-size", 0, "optional minimum text size")
	maxFindings := f.Int("max-findings", 1000, "maximum returned findings")
	var fonts fontList
	f.Var(&fonts, "font", "local font file; repeat for fallback")
	if err := parseFlags(f, args); err != nil {
		return err
	}
	if !nativePath(*input) {
		return agentErr("unsupported", errors.New("analyze currently supports native .gofig documents"))
	}
	if *minSize < 0 || math.IsNaN(*minSize) || math.IsInf(*minSize, 0) || *minSize > 2048 {
		return agentErr("invalid_arguments", errors.New("invalid min-font-size"))
	}
	doc, err := design.OpenPath(ctx, *input)
	if err != nil {
		return err
	}
	opts := diagnostics.Options{MinFontSize: float32(*minSize), MaxFindings: *maxFindings}
	if len(fonts) > 0 {
		opts.Fonts, err = fontfallback.Open(fonts...)
		if err != nil {
			return err
		}
	}
	report, err := diagnostics.AnalyzeNative(ctx, doc, opts)
	if err != nil {
		return err
	}
	return writeJSON(out, map[string]any{"schemaVersion": 1, "ok": true, "report": report})
}
