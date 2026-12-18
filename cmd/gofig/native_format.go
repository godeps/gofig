package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"flag"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/design"
	"github.com/godeps/gofig/design/figadapter"
	"github.com/godeps/gofig/design/scene"
	"github.com/godeps/gofig/design/visualexport"
	"github.com/godeps/gofig/operations"
	"github.com/godeps/gofig/preview"
	"github.com/godeps/gofig/render"
	"github.com/godeps/gofig/render/fontfallback"
	"github.com/godeps/gofig/render/textshape"
)

func nativePath(path string) bool {
	if strings.EqualFold(filepath.Ext(path), ".gofig") {
		return true
	}
	info, e := os.Stat(path)
	return e == nil && info.IsDir()
}
func saveNative(ctx context.Context, d *design.Document, dest string, directory bool) error {
	if directory {
		return d.SaveDirectory(ctx, dest)
	}
	if !strings.EqualFold(filepath.Ext(dest), ".gofig") {
		return errors.New("native archive output must end in .gofig")
	}
	return publishFile(dest, func(w io.Writer) error { return d.WriteArchive(ctx, w) })
}
func nativeRevision(ctx context.Context, d *design.Document) (string, error) { return d.Revision(ctx) }
func applyNative(ctx context.Context, input, dest string, directory, dry, inPlace bool, batch operationBatch, out io.Writer) error {
	d, e := design.OpenPath(ctx, input)
	if e != nil {
		return e
	}
	expected := batch.ExpectedRevision
	if inPlace || expected != "" {
		actual, e := nativeRevision(ctx, d)
		if e != nil {
			return e
		}
		if expected != "" && actual != expected {
			return agentErr("revision_conflict", errors.New("native revision mismatch"))
		}
		expected = actual
	}

	result, e := operations.ApplyNative(ctx, d, batch.Operations, opOptions())
	if e != nil {
		return wrapBatchError(e)
	}
	refs, targets := result.Refs, result.TargetIDs
	changedFiles := 0
	if dry {
		e = d.WriteArchive(ctx, io.Discard)
	} else if inPlace {
		changedFiles, e = design.UpdateDirectory(ctx, input, expected, d)
		if errors.Is(e, design.ErrRevisionConflict) {
			return agentErr("revision_conflict", e)
		}
		dest = input
	} else {
		e = saveNative(ctx, d, dest, directory)
	}
	if e != nil {
		return e
	}
	return writeJSON(out, map[string]any{"schemaVersion": 1, "ok": true, "format": "gofig", "dryRun": dry, "output": dest, "targetIDs": targets, "refs": refs, "changedFiles": changedFiles})
}
func queryNative(ctx context.Context, cmd, input, id, name, kind string, limit, offset, depth int, revision bool, out io.Writer) error {
	d, e := design.OpenPath(ctx, input)
	if e != nil {
		return e
	}
	reply := map[string]any{"schemaVersion": 1, "ok": true, "format": "gofig", "nodeCount": d.NodeCount()}
	if revision {
		r, e := nativeRevision(ctx, d)
		if e != nil {
			return e
		}
		reply["revision"] = r
	}
	if cmd == "validate" {
		if d.HasCompatibility() {
			_, report, e := figadapter.Project(ctx, d, false)
			if e != nil {
				return &agentError{Code: "compatibility_failed", Message: e.Error(), Details: report}
			}
			reply["compatibility"] = report
		}
		return writeJSON(out, reply)
	}
	if cmd == "inspect" {
		reply["pages"] = d.Pages()
		return writeJSON(out, reply)
	}
	var nodes []design.Node
	if cmd == "tree" {
		idx := d.ChildIndex()
		type item struct {
			n     design.Node
			depth int
		}
		stack := []item{}
		roots := idx[""]
		if id != "" {
			n, ok := d.Node(id)
			if !ok {
				return errors.New("node not found")
			}
			roots = []design.Node{n}
		}
		for i := len(roots) - 1; i >= 0; i-- {
			stack = append(stack, item{roots[i], 0})
		}
		for len(stack) > 0 {
			if e := ctx.Err(); e != nil {
				return e
			}
			i := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			nodes = append(nodes, i.n)
			if i.depth < depth {
				ch := idx[i.n.ID]
				for j := len(ch) - 1; j >= 0; j-- {
					stack = append(stack, item{ch[j], i.depth + 1})
				}
			}
		}
	} else if id != "" {
		n, ok := d.Node(id)
		if !ok {
			return agentErr("not_found", errors.New("node not found"))
		}
		nodes = []design.Node{n}
	} else {
		nodes = d.Nodes()
	}
	matches := []design.Node{}
	skipped := 0
	more := false
	for _, n := range nodes {
		if name != "" && !strings.Contains(strings.ToLower(n.Name), strings.ToLower(name)) {
			continue
		}
		if kind != "" && !strings.EqualFold(n.Type, kind) {
			continue
		}
		if skipped < offset {
			skipped++
			continue
		}
		if len(matches) == limit {
			more = true
			break
		}
		matches = append(matches, n)
	}
	reply["nodes"] = matches
	reply["hasMore"] = more
	reply["nextOffset"] = offset + len(matches)
	return writeJSON(out, reply)
}
func readCodec(ctx context.Context, path string) (*codec.Document, *os.File, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, nil, e
	}
	s, e := f.Stat()
	if e != nil || !s.Mode().IsRegular() {
		f.Close()
		return nil, nil, errors.New("source FIG must be regular")
	}
	a, e := codec.OpenArchive(f, s.Size())
	if e != nil {
		f.Close()
		return nil, nil, e
	}
	d, e := codec.OpenDocument(ctx, a)
	if e != nil {
		f.Close()
		return nil, nil, e
	}
	return d, f, nil
}
func convertAgent(ctx context.Context, cmd string, args []string, out, stderr io.Writer) error {
	f := commandFlags(cmd, stderr)
	input := f.String("input", "", "input file/directory")
	dest := f.String("output", "", "new output")
	directory := f.Bool("directory", false, "write native directory")
	allowLoss := f.Bool("allow-loss", false, "explicitly permit reported unsupported data loss")
	strictNative := f.Bool("strict-native", false, "reject sources outside independently editable native subset")
	confirm := f.Bool("confirm-no-writer", false, "confirm no active GoFig writer before recovery")
	indexedArchive := f.Bool("indexed-archive", false, "pack indexed v3 archive with direct block lookup")
	legacyArchive := f.Bool("legacy-archive", false, "pack in the legacy one-record-per-entry ZIP format")
	format := f.String("format", "fig", "export format: fig, svg, html, pdf")
	selection := f.String("id", "", "selected native node for visual export")
	vx := f.Float64("x", 0, "visual export viewport x")
	vy := f.Float64("y", 0, "visual export viewport y")
	vw := f.Float64("width", 0, "visual export viewport width")
	vh := f.Float64("height", 0, "visual export viewport height")
	pw := f.Int("pixels-width", 512, "visual export output width")
	ph := f.Int("pixels-height", 512, "visual export output height")
	shapeText := f.Bool("shape-text", false, "export OpenType shaped text as vector outlines")
	var fonts fontList
	f.Var(&fonts, "font", "visual export font file; repeat")
	if e := parseFlags(f, args); e != nil {
		return e
	}
	var visualFlags bool
	f.Visit(func(p *flag.Flag) {
		switch p.Name {
		case "format", "id", "x", "y", "width", "height", "pixels-width", "pixels-height", "font", "shape-text":
			visualFlags = true
		}
	})
	if cmd != "export" && visualFlags {
		return agentErr("invalid_arguments", errors.New("visual export flags require export"))
	}
	if cmd == "export" && *format != "fig" && *format != "svg" && *format != "html" && *format != "pdf" {
		return agentErr("invalid_arguments", errors.New("unknown export format"))
	}
	if cmd == "export" && *format == "fig" {
		var nonFormat bool
		f.Visit(func(p *flag.Flag) {
			switch p.Name {
			case "id", "x", "y", "width", "height", "pixels-width", "pixels-height", "font", "shape-text":
				nonFormat = true
			}
		})
		if nonFormat {
			return agentErr("invalid_arguments", errors.New("viewport/font flags require visual export format"))
		}
	}
	if *legacyArchive && *indexedArchive {
		return errors.New("archive modes are mutually exclusive")
	}
	if (*legacyArchive || *indexedArchive) && cmd != "pack" {
		return errors.New("archive mode flags are only supported by pack")
	}
	if cmd == "recover" {
		if *input == "" || !*confirm || *dest != "" {
			return errors.New("recover requires --input and --confirm-no-writer")
		}
		if e := design.RecoverDirectory(ctx, *input); e != nil {
			return e
		}
		return writeJSON(out, map[string]any{"schemaVersion": 1, "ok": true})
	}
	if *input == "" || *dest == "" {
		return agentErr("invalid_arguments", errors.New("input and output required"))
	}
	switch cmd {
	case "pack", "unpack":
		d, e := design.OpenPath(ctx, *input)
		if e != nil {
			return e
		}
		if *legacyArchive || *indexedArchive {
			if !strings.EqualFold(filepath.Ext(*dest), ".gofig") {
				return errors.New("native archive output must end in .gofig")
			}
			e = publishFile(*dest, func(w io.Writer) error {
				if *indexedArchive {
					return d.WriteIndexedArchive(ctx, w)
				}
				return d.WriteLegacyArchive(ctx, w)
			})
		} else {
			e = saveNative(ctx, d, *dest, cmd == "unpack")
		}
		if e != nil {
			return e
		}
		return writeJSON(out, map[string]any{"schemaVersion": 1, "ok": true, "output": *dest})
	case "import":
		source, src, e := readCodec(ctx, *input)
		if e != nil {
			return e
		}
		defer src.Close()
		fingerprint, e := hashSource(src)
		if e != nil {
			return e
		}
		var d *design.Document
		var report figadapter.Report
		if *strictNative && *allowLoss {
			return errors.New("strict-native and allow-loss are mutually exclusive")
		}
		if !*allowLoss && !*strictNative && !source.UsesEmbeddedSchema() {
			d, report, e = figadapter.ImportPreserving(ctx, source, fingerprint)
		} else {
			d, report, e = figadapter.Import(ctx, source, fingerprint, *allowLoss)
			if !*strictNative && !*allowLoss && errors.Is(e, figadapter.ErrLoss) {
				d, report, e = figadapter.ImportPreserving(ctx, source, fingerprint)
			}
		}
		if e != nil {
			return &agentError{Code: "conversion_failed", Message: e.Error(), Details: report}
		}
		if e = saveNative(ctx, d, *dest, *directory); e != nil {
			return e
		}
		return writeJSON(out, map[string]any{"schemaVersion": 1, "ok": true, "output": *dest, "compatibility": report})
	case "export":
		d, e := design.OpenPath(ctx, *input)
		if e != nil {
			return e
		}
		if *format != "fig" {
			if *directory || *allowLoss || *strictNative || *confirm || *selection == "" || *vw <= 0 || *vh <= 0 || math.IsNaN(*vw) || math.IsNaN(*vh) || math.IsInf(*vw, 0) || math.IsInf(*vh, 0) || *pw < 1 || *ph < 1 || *pw > 4096 || *ph > 4096 {
				return agentErr("invalid_arguments", errors.New("visual export requires explicit selection/viewport, no conversion loss or directory flags"))
			}
			if !strings.EqualFold(filepath.Ext(*dest), "."+*format) {
				return agentErr("invalid_arguments", errors.New("visual export extension must match format"))
			}
			var catalog *fontfallback.Catalog
			var shaping *textshape.Catalog
			if *shapeText {
				if len(fonts) == 0 {
					return agentErr("invalid_arguments", errors.New("shape-text requires explicit --font"))
				}
				shaping, e = textshape.Open(fonts...)
				if e != nil {
					return e
				}
			} else if len(fonts) > 0 {
				catalog, e = fontfallback.Open(fonts...)
				if e != nil {
					return e
				}
			}
			options := visualexport.Options{Selection: *selection, Viewport: preview.Viewport{Bounds: codec.Bounds{X: float32(*vx), Y: float32(*vy), Width: float32(*vw), Height: float32(*vh)}, Width: *pw, Height: *ph}, Fonts: catalog, Shaping: shaping}
			if e = publishFile(*dest, func(w io.Writer) error { return visualexport.Write(ctx, w, d, visualexport.Format(*format), options) }); e != nil {
				return e
			}
			return writeJSON(out, map[string]any{"schemaVersion": 1, "ok": true, "format": *format, "output": *dest, "scope": "independent-native-static-visual"})
		}
		target, report, e := figadapter.Project(ctx, d, *allowLoss)
		if e != nil {
			return &agentError{Code: "conversion_failed", Message: e.Error(), Details: report}
		}
		if e = publishFile(*dest, func(w io.Writer) error { return target.Write(ctx, w) }); e != nil {
			return e
		}
		return writeJSON(out, map[string]any{"schemaVersion": 1, "ok": true, "output": *dest, "compatibility": report})
	}
	return errors.New("unknown conversion command")
}
func diffAgent(ctx context.Context, args []string, out, stderr io.Writer) error {
	f := commandFlags("diff", stderr)
	base := f.String("base", "", "native base")
	target := f.String("target", "", "native target")
	if e := parseFlags(f, args); e != nil {
		return e
	}
	a, e := design.OpenPath(ctx, *base)
	if e != nil {
		return e
	}
	b, e := design.OpenPath(ctx, *target)
	if e != nil {
		return e
	}
	result, e := design.Diff(ctx, a, b)
	if e != nil {
		return e
	}
	return writeJSON(out, map[string]any{"schemaVersion": 1, "ok": true, "diff": result})
}
func mergeNative(ctx context.Context, base, ours, theirs, dest, resolutionFile string, directory bool, out io.Writer) error {
	a, e := design.OpenPath(ctx, base)
	if e != nil {
		return e
	}
	b, e := design.OpenPath(ctx, ours)
	if e != nil {
		return e
	}
	c, e := design.OpenPath(ctx, theirs)
	if e != nil {
		return e
	}
	var resolutions map[string]string
	if resolutionFile != "" {
		data, e := fileBytes(resolutionFile, maxOpsBytes)
		if e != nil {
			return e
		}
		if e = json.Unmarshal(data, &resolutions); e != nil {
			return e
		}
	}
	merged, conflicts, e := design.Merge(ctx, a, b, c, resolutions)
	if e != nil {
		return e
	}
	if len(conflicts) > 0 {
		return &agentError{Code: "merge_conflict", Message: "unresolved native merge conflicts", Details: conflicts}
	}
	if merged.HasCompatibility() {
		if _, report, e := figadapter.Project(ctx, merged, false); e != nil {
			return &agentError{Code: "compatibility_failed", Message: e.Error(), Details: report}
		}
	}
	if e = saveNative(ctx, merged, dest, directory); e != nil {
		return e
	}
	return writeJSON(out, map[string]any{"schemaVersion": 1, "ok": true, "output": dest})
}
func renderNative(ctx context.Context, input, idText, dest string, viewport preview.Viewport, fonts []string, backend, projection string, shapeText bool, out io.Writer) error {
	d, e := design.OpenPath(ctx, input)
	if e != nil {
		return e
	}
	var png []byte
	if projection == "direct" || (projection == "auto" && !d.HasCompatibility()) {
		png, e = renderWithBackend(ctx, backend, fonts, shapeText, func(_ *render.Renderer) (render.Frame, error) {
			projected, err := scene.Project(ctx, d, idText, viewport)
			return projected.Frame, err
		})
	} else {
		model, report, err := figadapter.Project(ctx, d, false)
		if err != nil {
			return err
		}
		mapped, ok := report.ResolveNativeID(idText)
		if !ok {
			return errors.New("native node not found")
		}
		id, err := codec.ParseID(mapped)
		if err != nil {
			return err
		}
		png, e = renderWithBackend(ctx, backend, fonts, shapeText, func(r *render.Renderer) (render.Frame, error) {
			return preview.NewLayoutView(model, r).SelectionFrame(ctx, []codec.ID{id}, viewport)
		})
	}
	if e != nil {
		return e
	}
	if e = publishFile(dest, func(w io.Writer) error { _, e := w.Write(png); return e }); e != nil {
		return e
	}
	return writeJSON(out, map[string]any{"schemaVersion": 1, "ok": true, "output": dest, "backend": backend})
}
