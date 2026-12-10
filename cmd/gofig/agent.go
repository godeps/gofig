package main

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/godeps/gofig"
	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/design"
	"github.com/godeps/gofig/render"
)

//go:embed operations.schema.json
var operationSchema []byte

const maxOpsBytes = 16 << 20
const maxOps = 10000
const maxAssetBytes = 64 << 20

type agentError struct {
	Code           string `json:"code"`
	Message        string `json:"message"`
	Details        any    `json:"details,omitempty"`
	OperationIndex *int   `json:"operationIndex,omitempty"`
}

func (e *agentError) Error() string         { return e.Message }
func agentErr(code string, err error) error { return &agentError{Code: code, Message: err.Error()} }
func writeJSON(out io.Writer, value any) error {
	if err := json.MarshalWrite(out, value); err != nil {
		return err
	}
	_, err := io.WriteString(out, "\n")
	return err
}
func agentCommand(ctx context.Context, cmd string, args []string, out, stderr io.Writer) error {
	var err error
	switch cmd {
	case "version", "capabilities", "tools", "schema":
		err = describeAgent(cmd, args, out, stderr)
	case "create":
		err = createAgent(ctx, args, out, stderr)
	case "lookup":
		err = lookupAgent(ctx, args, out, stderr)
	case "query", "tree", "validate", "inspect-native":
		if cmd == "inspect-native" {
			cmd = "inspect"
		}
		err = queryAgent(ctx, cmd, args, out, stderr)
	case "apply":
		err = applyAgent(ctx, args, out, stderr)
	case "render":
		err = renderAgent(ctx, args, out, stderr)
	case "merge":
		err = mergeAgent(ctx, args, out, stderr)
	case "pack", "unpack", "import", "export", "recover":
		err = convertAgent(ctx, cmd, args, out, stderr)
	case "diff":
		err = diffAgent(ctx, args, out, stderr)
	default:
		err = errors.New("unknown command")
	}
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return err
	}
	var ae *agentError
	if !errors.As(err, &ae) {
		code := "operation_failed"
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			code = "cancelled"
		}
		if errors.Is(err, render.ErrUnavailable) {
			code = "unsupported"
		}
		if errors.Is(err, os.ErrExist) {
			code = "output_exists"
		}
		ae = &agentError{Code: code, Message: err.Error()}
	}
	_ = writeJSON(out, map[string]any{"schemaVersion": 1, "ok": false, "error": ae})
	return ae
}

func describeAgent(cmd string, args []string, out, stderr io.Writer) error {
	f := commandFlags(cmd, stderr)
	if err := parseFlags(f, args); err != nil {
		return agentErr("invalid_arguments", err)
	}
	version := "devel"
	revision := ""
	if info, ok := debug.ReadBuildInfo(); ok {
		if info.Main.Version != "" {
			version = info.Main.Version
		}
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" {
				revision = s.Value
			}
		}
	}
	operations := []string{"add", "rename", "set-text", "resize", "set-position", "set-fill", "set-typography", "reparent", "delete", "replace-image"}
	result := map[string]any{"schemaVersion": 1, "ok": true}
	switch cmd {
	case "schema":
		_, err := out.Write(operationSchema)
		return err
	case "version":
		result["version"] = version
		result["revision"] = revision
	case "capabilities":
		result["version"] = version
		result["revision"] = revision
		result["formats"] = []string{"fig", "gofig"}
		result["nativeFormatVersion"] = 1
		result["nativeArchiveVersions"] = []int{1, 2, 3}
		result["nativeFormatExperimental"] = true
		result["nativeModelTypes"] = []string{"PAGE", "FRAME", "GROUP", "RECTANGLE", "ELLIPSE", "TEXT"}
		result["nativeLimitations"] = []string{"advanced FIG source fragments preserved; supported text/geometry/paint and new layers; some advanced edits restricted", "native render uses derived in-memory FIG model", "native font weight editing not yet supported"}
		result["operations"] = operations
		result["nativeRenderer"] = nativeBuild
		result["commands"] = []string{"create", "inspect", "query", "lookup", "tree", "apply", "validate", "merge", "render", "version", "capabilities", "tools", "schema", "pack", "unpack", "import", "export", "diff", "recover"}
		result["renderRequiresNative"] = true
		result["lookupValidationScopes"] = []string{"fig-structure-and-selected-layer", "gofig-selected-record"}
		result["experimentalCompactFIG"] = true
	default:
		result["operations"] = operations
		result["protocol"] = "gofig.agent/v1"
		result["schemaPath"] = "cmd/gofig/operations.schema.json"
	}
	return writeJSON(out, result)
}
func openAgent(ctx context.Context, path string, compact bool) (*fig.Document, *os.File, error) {
	if path == "" {
		return nil, nil, agentErr("invalid_arguments", errors.New("--input is required"))
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, nil, errors.New("input must be a regular FIG file")
	}
	opener := fig.Open
	if compact {
		opener = fig.OpenCompact
	}
	d, err := opener(ctx, f, info.Size())
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return d, f, nil
}
func createAgent(ctx context.Context, args []string, out, stderr io.Writer) error {
	f := commandFlags("create", stderr)
	page := f.String("page", "Page 1", "page name")
	dest := f.String("output", "", "new FIG/GoFig")
	format := f.String("format", "", "fig or gofig (inferred from output extension)")
	directory := f.Bool("directory", false, "native directory")
	if err := parseFlags(f, args); err != nil {
		return err
	}
	if *dest == "" {
		return agentErr("invalid_arguments", errors.New("--output is required"))
	}
	if *format != "" && *format != "fig" && *format != "gofig" {
		return errors.New("unsupported format")
	}
	if *format == "gofig" || (*format == "" && (nativePath(*dest) || *directory)) {
		d, e := design.New(*page)
		if e != nil {
			return e
		}
		if e = saveNative(ctx, d, *dest, *directory); e != nil {
			return e
		}
		return writeJSON(out, map[string]any{"schemaVersion": 1, "ok": true, "format": "gofig", "pageId": d.Pages()[0].ID, "output": *dest})
	}
	if *directory || nativePath(*dest) {
		return errors.New("FIG output cannot be a native .gofig path")
	}
	d, err := fig.New(ctx, *page)
	if err != nil {
		return err
	}
	if err := writeDocument(ctx, d, *dest); err != nil {
		return err
	}
	return writeJSON(out, map[string]any{"schemaVersion": 1, "ok": true, "pageId": d.Pages()[0].String(), "output": *dest})
}

type layerSummary struct {
	ID         string  `json:"id"`
	Parent     string  `json:"parent,omitempty"`
	Kind       string  `json:"type"`
	Name       string  `json:"name"`
	Text       string  `json:"text,omitempty"`
	Width      float32 `json:"width"`
	Height     float32 `json:"height"`
	X          float32 `json:"x"`
	Y          float32 `json:"y"`
	ChildCount int     `json:"childCount"`
}

func summarize(n fig.Layer) layerSummary {
	parent := ""
	if n.HasParent {
		parent = n.Parent.String()
	}
	return layerSummary{n.ID.String(), parent, n.Kind, n.Name, n.Text, n.Width, n.Height, n.Transform[2], n.Transform[5], len(n.Children)}
}
func queryAgent(ctx context.Context, cmd string, args []string, out, stderr io.Writer) error {
	f := commandFlags(cmd, stderr)
	compact := f.Bool("compact", false, "use experimental compact full FIG edit model")
	input := f.String("input", "", "source FIG")
	idText := f.String("id", "", "root/node ID")
	name := f.String("name", "", "name substring")
	kind := f.String("type", "", "node type")
	limit := f.Int("limit", 100, "maximum results (1..1000)")
	offset := f.Int("offset", 0, "matching record offset")
	depth := f.Int("depth", 8, "tree depth (0..256)")
	revision := f.Bool("revision", false, "include source revision")
	if err := parseFlags(f, args); err != nil {
		return err
	}
	if *limit < 1 || *limit > 1000 || *offset < 0 || *depth < 0 || *depth > 256 {
		return agentErr("invalid_arguments", errors.New("invalid query bounds"))
	}
	if nativePath(*input) {
		if *compact {
			return agentErr("invalid_arguments", errors.New("--compact is a FIG-only option"))
		}
		return queryNative(ctx, cmd, *input, *idText, *name, *kind, *limit, *offset, *depth, *revision, out)
	}
	doc, src, err := openAgent(ctx, *input, *compact)
	if err != nil {
		return err
	}
	defer src.Close()
	if cmd == "validate" {
		if e := doc.CheckCompatibility(ctx); e != nil {
			return agentErr("compatibility_failed", e)
		}
		return writeJSON(out, map[string]any{"schemaVersion": 1, "ok": true, "nodeCount": doc.NodeCount()})
	}
	results := make([]layerSummary, 0, min(*limit, 128))
	matched := 0
	match := func(n fig.Layer) bool {
		if *kind != "" && !strings.EqualFold(n.Kind, *kind) {
			return true
		}
		if *name != "" && !strings.Contains(strings.ToLower(n.Name), strings.ToLower(*name)) {
			return true
		}
		if matched >= *offset {
			if len(results) == *limit {
				return false
			}
			results = append(results, summarize(n))
		}
		matched++
		return true
	}
	more := false
	if cmd == "tree" {
		root := doc.Root()
		if *idText != "" {
			root, err = fig.ParseID(*idText)
			if err != nil {
				return err
			}
		}
		type item struct {
			id    fig.ID
			depth int
		}
		stack := []item{{root, 0}}
		for len(stack) > 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			i := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			n, ok := doc.Layer(i.id)
			if !ok {
				return errors.New("tree node missing")
			}
			if !match(n) {
				more = true
				break
			}
			if i.depth < *depth {
				for j := len(n.Children) - 1; j >= 0; j-- {
					stack = append(stack, item{n.Children[j], i.depth + 1})
				}
			}
		}
	} else if *idText != "" {
		id, e := fig.ParseID(*idText)
		if e != nil {
			return e
		}
		n, ok := doc.Layer(id)
		if !ok {
			return agentErr("not_found", errors.New("node not found"))
		}
		match(n)
	} else {
		for _, id := range doc.Nodes() {
			if err := ctx.Err(); err != nil {
				return err
			}
			n, ok := doc.Layer(id)
			if !ok {
				continue
			}
			if !match(n) {
				more = true
				break
			}
		}
	}
	reply := map[string]any{"schemaVersion": 1, "ok": true, "nodes": results, "hasMore": more, "nextOffset": *offset + len(results), "nodeCount": doc.NodeCount()}
	if *revision {
		hash, e := hashSource(src)
		if e != nil {
			return e
		}
		reply["revision"] = hash
	}
	return writeJSON(out, reply)
}

type operation struct {
	Op         string        `json:"op"`
	ID         string        `json:"id,omitempty"`
	Ref        string        `json:"ref,omitempty"`
	Parent     string        `json:"parent,omitempty"`
	Kind       string        `json:"type,omitempty"`
	Name       *string       `json:"name,omitempty"`
	Text       *string       `json:"text,omitempty"`
	X          *float32      `json:"x,omitempty"`
	Y          *float32      `json:"y,omitempty"`
	Width      *float32      `json:"width,omitempty"`
	Height     *float32      `json:"height,omitempty"`
	Color      *design.Color `json:"color,omitempty"`
	Font       string        `json:"font,omitempty"`
	FontStyle  string        `json:"fontStyle,omitempty"`
	FontSize   *float32      `json:"fontSize,omitempty"`
	FontWeight *float32      `json:"fontWeight,omitempty"`
	Image      string        `json:"image,omitempty"`
}
type operationBatch struct {
	SchemaVersion    int         `json:"schemaVersion"`
	ExpectedRevision string      `json:"expectedRevision,omitempty"`
	Operations       []operation `json:"operations"`
}

func boundedRead(r io.Reader, max int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, agentErr("resource_limit", errors.New("input exceeds limit"))
	}
	return b, nil
}
func fileBytes(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	i, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !i.Mode().IsRegular() {
		return nil, errors.New("input is not a regular file")
	}
	if i.Size() > max {
		return nil, agentErr("resource_limit", errors.New("input exceeds limit"))
	}
	return boundedRead(f, max)
}
func hashSource(src *os.File) (string, error) {
	i, err := src.Stat()
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, err = io.Copy(h, io.NewSectionReader(src, 0, i.Size()))
	return hex.EncodeToString(h.Sum(nil)), err
}
func applyAgent(ctx context.Context, args []string, out, stderr io.Writer) error {
	f := commandFlags("apply", stderr)
	compact := f.Bool("compact", false, "use experimental compact full FIG edit model")
	input := f.String("input", "", "source FIG")
	dest := f.String("output", "", "new FIG")
	ops := f.String("ops", "", "JSON operations file or - for stdin")
	dry := f.Bool("dry-run", false, "validate without publication")
	directory := f.Bool("directory", false, "native directory output")
	inPlace := f.Bool("in-place", false, "journaled incremental native directory edit")
	_ = f.Bool("json", true, "emit structured JSON")
	if err := parseFlags(f, args); err != nil {
		return err
	}
	if *ops == "" || (!*dry && !*inPlace && *dest == "") || (*inPlace && *dest != "") {
		return agentErr("invalid_arguments", errors.New("--ops and --output (unless dry-run) required"))
	}
	var data []byte
	var err error
	if *ops == "-" {
		data, err = boundedRead(os.Stdin, maxOpsBytes)
	} else {
		data, err = fileBytes(*ops, maxOpsBytes)
	}
	if err != nil {
		return err
	}
	var batch operationBatch
	if err = json.Unmarshal(data, &batch, json.RejectUnknownMembers(true)); err != nil {
		return agentErr("invalid_arguments", err)
	}
	if batch.SchemaVersion != 1 || len(batch.Operations) > maxOps || len(batch.Operations) == 0 {
		return agentErr("invalid_arguments", errors.New("invalid schema version or operation count"))
	}
	var aggregate int64
	for i, op := range batch.Operations {
		if err := validateOperation(op); err != nil {
			return &agentError{Code: "invalid_arguments", Message: err.Error(), OperationIndex: &i}
		}
		if op.Image != "" {
			info, err := os.Lstat(op.Image)
			if err != nil {
				return &agentError{Code: "invalid_arguments", Message: err.Error(), OperationIndex: &i}
			}
			if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > maxAssetBytes {
				return &agentError{Code: "resource_limit", Message: "image must be a bounded regular file (not symlink)", OperationIndex: &i}
			}
			aggregate += info.Size()
			if aggregate > design.MaxTotalAssetBytes {
				return agentErr("resource_limit", errors.New("batch image byte budget exceeded"))
			}
		}
	}

	if nativePath(*input) {
		if *compact {
			return agentErr("invalid_arguments", errors.New("--compact is a FIG-only option"))
		}
		return applyNative(ctx, *input, *dest, *directory, *dry, *inPlace, batch, out)
	}
	if *directory || *inPlace || (!*dry && nativePath(*dest)) {
		return errors.New("native output requires GoFig input or explicit import")
	}
	doc, src, err := openAgent(ctx, *input, *compact)
	if err != nil {
		return err
	}
	defer src.Close()
	if batch.ExpectedRevision != "" {
		actual, e := hashSource(src)
		if e != nil {
			return e
		}
		if actual != batch.ExpectedRevision {
			return agentErr("revision_conflict", errors.New("input SHA256 does not match expectedRevision"))
		}
	}
	defaultFont := ""
	refs := map[string]fig.ID{}
	changed := make([]string, 0, len(batch.Operations))
	err = doc.Edit(func(draft *fig.Document) error {
		for i, op := range batch.Operations {
			if e := ctx.Err(); e != nil {
				return e
			}
			if op.Op == "add" && op.Kind == "TEXT" && op.Font == "" {
				if defaultFont == "" {
					defaultFont = defaultComposeFont()
				}
				op.Font = defaultFont
			}
			id, e := executeOperation(ctx, draft, op, refs)
			if e != nil {
				code := "operation_failed"
				var detail *agentError
				if errors.As(e, &detail) {
					code = detail.Code
				}
				return &agentError{Code: code, Message: e.Error(), OperationIndex: &i}
			}
			changed = append(changed, id.String())
		}
		return nil
	})
	if err != nil {
		return err
	}
	if *dry {
		err = doc.Write(ctx, io.Discard)
	} else {
		err = writeDocument(ctx, doc, *dest)
	}
	if err != nil {
		return err
	}
	mapped := map[string]string{}
	for k, v := range refs {
		mapped[k] = v.String()
	}
	return writeJSON(out, map[string]any{"schemaVersion": 1, "ok": true, "dryRun": *dry, "output": *dest, "targetIDs": changed, "refs": mapped})
}
func resolveID(d *fig.Document, value string, refs map[string]fig.ID) (fig.ID, error) {
	if value == "$page" {
		return d.Pages()[0], nil
	}
	if strings.HasPrefix(value, "$") {
		id, ok := refs[value[1:]]
		if !ok {
			return id, errors.New("unknown temporary reference")
		}
		return id, nil
	}
	return fig.ParseID(value)
}
func figColor(c *design.Color) *fig.Color {
	if c == nil {
		return nil
	}
	return &fig.Color{R: c.R, G: c.G, B: c.B, A: c.A}
}
func number(p *float32, defaultValue float32) float32 {
	if p != nil {
		return *p
	}
	return defaultValue
}
func str(p *string) string {
	if p != nil {
		return *p
	}
	return ""
}
func executeOperation(ctx context.Context, d *fig.Document, o operation, refs map[string]fig.ID) (fig.ID, error) {
	if o.Op == "add" {
		if o.Kind == "PAGE" {
			if o.Parent != "" || o.Width != nil || o.Height != nil || o.X != nil || o.Y != nil || o.Color != nil || o.Image != "" {
				return fig.ID{}, errors.New("page cannot have parent or geometry")
			}
			if o.Ref != "" {
				if strings.HasPrefix(o.Ref, "$") || o.Ref == "page" {
					return fig.ID{}, errors.New("invalid temporary reference")
				}
				if _, ok := refs[o.Ref]; ok {
					return fig.ID{}, errors.New("duplicate reference")
				}
			}
			id, e := d.AddPage(ctx, str(o.Name))
			if e == nil && o.Ref != "" {
				refs[o.Ref] = id
			}
			return id, e
		}

		parent, e := resolveID(d, o.Parent, refs)
		if e != nil {
			return fig.ID{}, e
		}
		if o.Width == nil || o.Height == nil {
			return fig.ID{}, errors.New("add requires width and height")
		}
		if o.Ref != "" {
			if strings.HasPrefix(o.Ref, "$") || o.Ref == "page" {
				return fig.ID{}, errors.New("invalid temporary reference")
			}
			if _, ok := refs[o.Ref]; ok {
				return fig.ID{}, errors.New("duplicate temporary reference")
			}
		}
		spec := fig.LayerSpec{Parent: parent, Kind: o.Kind, Name: str(o.Name), Bounds: fig.Bounds{X: number(o.X, 0), Y: number(o.Y, 0), Width: *o.Width, Height: *o.Height}, Solid: figColor(o.Color), Text: str(o.Text), FontFamily: o.Font, FontStyle: o.FontStyle, FontSize: number(o.FontSize, 16)}
		if o.Image != "" {
			spec.Image, e = fileBytes(o.Image, maxAssetBytes)
			if e != nil {
				return fig.ID{}, e
			}
		}
		if o.Kind == "TEXT" {
			if spec.FontFamily == "" {
				spec.FontFamily = defaultComposeFont()
			}
			if spec.FontStyle == "" {
				spec.FontStyle = "Regular"
			}
		}
		id, e := d.AddLayer(ctx, spec)
		if e == nil && o.Ref != "" {
			refs[o.Ref] = id
		}
		return id, e
	}
	id, e := resolveID(d, o.ID, refs)
	if e != nil {
		return id, e
	}
	switch o.Op {
	case "rename":
		if o.Name == nil {
			return id, errors.New("rename requires name")
		}
		e = d.Rename(ctx, id, *o.Name)
	case "set-text":
		if o.Text == nil {
			return id, errors.New("set-text requires text")
		}
		e = d.SetText(ctx, id, *o.Text)
	case "resize":
		if o.Width != nil && o.Height != nil {
			e = d.Resize(ctx, id, *o.Width, *o.Height)
		} else if o.Width != nil {
			e = d.ResizeAxis(ctx, id, "width", *o.Width)
		} else if o.Height != nil {
			e = d.ResizeAxis(ctx, id, "height", *o.Height)
		} else {
			e = errors.New("resize requires width or height")
		}
	case "set-position":
		e = d.SetPosition(ctx, id, o.X, o.Y)
	case "set-fill":
		if o.Color == nil {
			return id, errors.New("set-fill requires color")
		}
		e = d.SetSolidFill(ctx, id, *figColor(o.Color))
	case "replace-image":
		if o.Image == "" {
			return id, errors.New("replace-image requires image")
		}
		data, err := fileBytes(o.Image, maxAssetBytes)
		if err != nil {
			return id, err
		}
		e = d.SetImageFill(ctx, id, data)
	case "set-typography":
		e = d.SetTextTypography(ctx, id, o.FontSize, o.FontWeight)
	case "delete":
		e = d.Delete(ctx, id)
	case "reparent":
		var p fig.ID
		p, e = resolveID(d, o.Parent, refs)
		if e == nil {
			e = d.Reparent(ctx, id, p)
		}
	default:
		e = agentErr("unsupported", fmt.Errorf("unsupported operation %q", o.Op))
	}
	return id, e
}

type fontList []string

func (f *fontList) String() string { return strings.Join(*f, ",") }
func (f *fontList) Set(value string) error {
	path, err := filepath.Abs(value)
	if err != nil {
		return err
	}
	*f = append(*f, path)
	return nil
}
func renderAgent(ctx context.Context, args []string, out, stderr io.Writer) error {
	f := commandFlags("render", stderr)
	compact := f.Bool("compact", false, "use experimental compact full FIG edit model")
	input := f.String("input", "", "source FIG")
	idText := f.String("id", "", "node ID")
	dest := f.String("output", "", "new PNG")
	x := f.Float64("x", 0, "viewport x")
	y := f.Float64("y", 0, "viewport y")
	w := f.Float64("width", 0, "viewport width")
	h := f.Float64("height", 0, "viewport height")
	pw := f.Int("pixels-width", 512, "output width")
	ph := f.Int("pixels-height", 512, "output height")
	var fonts fontList
	f.Var(&fonts, "font", "absolute/local font file; repeat for fallback")
	if err := parseFlags(f, args); err != nil {
		return err
	}
	if !nativeBuild {
		return render.ErrUnavailable
	}
	if *dest == "" || *idText == "" || *w <= 0 || *h <= 0 || math.IsInf(*w, 0) || math.IsInf(*h, 0) || *pw < 1 || *ph < 1 || *pw > 4096 || *ph > 4096 {
		return errors.New("render requires explicit viewport, node ID and output PNG")
	}
	if nativePath(*input) {
		if *compact {
			return agentErr("invalid_arguments", errors.New("--compact is a FIG-only option"))
		}
		return renderNative(ctx, *input, *idText, *dest, fig.Viewport{Bounds: fig.Bounds{X: float32(*x), Y: float32(*y), Width: float32(*w), Height: float32(*h)}, Width: *pw, Height: *ph}, fonts, out)
	}
	doc, src, err := openAgent(ctx, *input, *compact)
	if err != nil {
		return err
	}
	defer src.Close()
	id, err := fig.ParseID(*idText)
	if err != nil {
		return err
	}
	r, err := render.NewRenderer(fonts)
	if err != nil {
		return err
	}
	defer r.Close()
	frame, err := doc.PreviewWithRenderer(ctx, id, fig.Viewport{Bounds: fig.Bounds{X: float32(*x), Y: float32(*y), Width: float32(*w), Height: float32(*h)}, Width: *pw, Height: *ph}, r)
	if err != nil {
		return err
	}
	png, err := r.PNG(ctx, frame)
	if err != nil {
		return err
	}
	if err := publishFile(*dest, func(w io.Writer) error { _, e := w.Write(png); return e }); err != nil {
		return err
	}
	return writeJSON(out, map[string]any{"schemaVersion": 1, "ok": true, "output": *dest})
}
func publishFile(dest string, write func(io.Writer) error) error {
	if dest == "" {
		return errors.New("output required")
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".gofig-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err = write(tmp); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Link(tmp.Name(), dest)
}
func mergeAgent(ctx context.Context, args []string, out, stderr io.Writer) error {
	f := commandFlags("merge", stderr)
	base := f.String("base", "", "base FIG")
	ours := f.String("ours", "", "current FIG")
	theirs := f.String("theirs", "", "candidate FIG")
	dest := f.String("output", "", "new FIG/GoFig")
	resolutionFile := f.String("resolutions", "", "native conflict resolutions JSON")
	directory := f.Bool("directory", false, "native directory output")
	if err := parseFlags(f, args); err != nil {
		return err
	}
	if *dest == "" {
		return errors.New("output required")
	}
	if nativePath(*base) || nativePath(*ours) || nativePath(*theirs) {
		if !nativePath(*base) || !nativePath(*ours) || !nativePath(*theirs) {
			return errors.New("merge formats differ")
		}
		return mergeNative(ctx, *base, *ours, *theirs, *dest, *resolutionFile, *directory, out)
	}
	if *directory || *resolutionFile != "" {
		return errors.New("these flags require native GoFig inputs")
	}
	archives := make([]*codec.Archive, 0, 3)
	for _, path := range []string{*base, *ours, *theirs} {
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("input must be regular")
		}
		a, err := codec.OpenArchive(file, info.Size())
		if err != nil {
			return err
		}
		archives = append(archives, a)
	}
	var conflicts []codec.MergeConflict
	err := publishFile(*dest, func(w io.Writer) error {
		var e error
		conflicts, e = codec.MergeArchives(ctx, archives[0], archives[1], archives[2], nil, w)
		if e != nil {
			return e
		}
		if len(conflicts) > 0 {
			return &agentError{Code: "merge_conflict", Message: "unresolved FIG merge conflicts", Details: conflicts}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return writeJSON(out, map[string]any{"schemaVersion": 1, "ok": true, "output": *dest})
}

func validateOperation(o operation) error {
	allowed := map[string][]string{
		"add":    {"ref", "parent", "type", "name", "text", "x", "y", "width", "height", "color", "font", "fontStyle", "fontSize", "image"},
		"rename": {"id", "name"}, "set-text": {"id", "text"}, "resize": {"id", "width", "height"},
		"set-position": {"id", "x", "y"}, "set-fill": {"id", "color"}, "replace-image": {"id", "image"},
		"set-typography": {"id", "fontSize", "fontWeight"}, "reparent": {"id", "parent"}, "delete": {"id"},
	}
	fields, ok := allowed[o.Op]
	if !ok {
		return fmt.Errorf("unknown operation %q", o.Op)
	}
	present := map[string]bool{"id": o.ID != "", "ref": o.Ref != "", "parent": o.Parent != "", "type": o.Kind != "", "name": o.Name != nil, "text": o.Text != nil, "x": o.X != nil, "y": o.Y != nil, "width": o.Width != nil, "height": o.Height != nil, "color": o.Color != nil, "font": o.Font != "", "fontStyle": o.FontStyle != "", "fontSize": o.FontSize != nil, "fontWeight": o.FontWeight != nil, "image": o.Image != ""}
	for name, yes := range present {
		if yes && !slices.Contains(fields, name) {
			return fmt.Errorf("field %s is not allowed for %s", name, o.Op)
		}
	}
	if o.Op == "add" {
		if o.Kind == "" || o.Kind != "PAGE" && (o.Parent == "" || o.Width == nil || o.Height == nil) {
			return errors.New("add requires type, parent and dimensions (except page)")
		}
		if o.Kind != "TEXT" && (o.Text != nil || o.Font != "" || o.FontStyle != "" || o.FontSize != nil) {
			return errors.New("text attributes require TEXT")
		}
		if o.Image != "" && (o.Kind != "RECTANGLE" || o.Color != nil) {
			return errors.New("image requires a rectangle without solid fill")
		}
		return nil
	}
	if o.ID == "" {
		return errors.New("operation requires id")
	}
	return nil
}
