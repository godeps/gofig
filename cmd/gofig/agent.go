package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"flag"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/godeps/gofig"
	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/design"
	"github.com/godeps/gofig/design/scene"
	"github.com/godeps/gofig/design/visualexport"
	"github.com/godeps/gofig/operations"
	"github.com/godeps/gofig/render"
	"github.com/godeps/gofig/render/raster"
)

const maxOpsBytes = 16 << 20
const maxOps = operations.MaxOps
const maxAssetBytes = operations.MaxAssetBytes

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
	case "prepare":
		err = prepareAgent(ctx, args, out, stderr)
	case "analyze":
		err = analyzeAgent(ctx, args, out, stderr)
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
		if errors.Is(err, render.ErrUnavailable) || errors.Is(err, raster.ErrUnsupported) || errors.Is(err, scene.ErrUnsupported) || errors.Is(err, visualexport.ErrUnsupported) {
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
	names := operations.Names()
	result := map[string]any{"schemaVersion": 1, "ok": true}
	switch cmd {
	case "schema":
		_, err := out.Write(operations.Schema())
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
		result["nativeModelTypes"] = []string{"PAGE", "FRAME", "GROUP", "RECTANGLE", "ELLIPSE", "TEXT", "VECTOR"}
		result["nativeLimitations"] = []string{"advanced FIG source fragments preserved; supported text/geometry/paint and new layers; some advanced edits restricted", "compatibility-backed native rendering uses derived FIG model; independent native rendering defaults to direct scene projection", "native font weight editing not yet supported"}
		result["operations"] = names
		result["nativeOnlyOperations"] = []string{"set-appearance", "set-layout", "set-variables", "set-bindings", "set-component", "set-text-format", "set-variable-modes", "set-paints", "set-vector"}
		result["nativeAppearanceExtension"] = "gofig.appearance/v1"
		result["nativeResourceExtensions"] = []string{"gofig.layout/v1", "gofig.variables/v1", "gofig.bindings/v1", "gofig.component/v1", "gofig.typography/v1", "gofig.variable-modes/v1", "gofig.paints/v1", "gofig.vector/v1"}
		result["nativeRenderer"] = nativeBuild
		result["figValidationProfiles"] = []string{"static", "large-static"}
		if nativeBuild {
			result["figValidationProfiles"] = append(result["figValidationProfiles"].([]string), "native-drawing", "large-native-drawing")
		}
		result["preparedBundleProfiles"] = []string{"ordinary", "large", "compact"}
		result["commands"] = []string{"create", "inspect", "query", "lookup", "tree", "apply", "validate", "prepare", "analyze", "merge", "render", "version", "capabilities", "tools", "schema", "pack", "unpack", "import", "export", "diff", "recover"}
		result["renderRequiresNative"] = false
		result["defaultRenderBackend"] = defaultBackend()
		result["availableRenderBackends"] = []string{"raster"}
		if nativeBuild {
			result["availableRenderBackends"] = []string{"skia", "raster"}
		}
		result["pureRenderer"] = true
		result["renderBackends"] = []string{"skia", "raster", "native", "pure"}
		result["preferredRenderBackends"] = result["availableRenderBackends"]
		result["renderBackendAliases"] = map[string]string{"native": "skia", "pure": "raster"}
		result["rasterRenderer"] = true
		result["rasterTextShaping"] = true
		result["nativeProjections"] = []string{"auto", "direct", "fig"}
		result["visualExportFormats"] = []string{"svg", "html", "pdf"}
		result["lookupValidationScopes"] = []string{"fig-structure-and-selected-layer", "gofig-selected-record"}
		result["experimentalCompactFIG"] = true
	default:
		result["operations"] = names
		result["protocol"] = "gofig.agent/v1"
		result["schemaPath"] = "operations/operations.schema.json"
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
	compact := f.Bool("compact", false, "force compact storage for any FIG size")
	input := f.String("input", "", "source FIG")
	idText := f.String("id", "", "root/node ID")
	name := f.String("name", "", "name substring")
	kind := f.String("type", "", "node type")
	limit := f.Int("limit", 100, "maximum results (1..1000)")
	offset := f.Int("offset", 0, "matching record offset")
	depth := f.Int("depth", 8, "tree depth (0..256)")
	revision := f.Bool("revision", false, "include source revision")
	var large bool
	var fonts fontList
	if cmd == "validate" {
		f.BoolVar(&large, "large", false, "use bounded large-scene admission for FIG")
		f.Var(&fonts, "font", "verify native drawing with explicit local fonts; repeat")
	}
	if err := parseFlags(f, args); err != nil {
		return err
	}
	if *limit < 1 || *limit > 1000 || *offset < 0 || *depth < 0 || *depth > 256 {
		return agentErr("invalid_arguments", errors.New("invalid query bounds"))
	}
	if nativePath(*input) {
		if *compact || large || len(fonts) > 0 {
			return agentErr("invalid_arguments", errors.New("--compact, --large and validation --font are FIG-only options"))
		}
		return queryNative(ctx, cmd, *input, *idText, *name, *kind, *limit, *offset, *depth, *revision, out)
	}
	doc, src, err := openAgent(ctx, *input, *compact)
	if err != nil {
		return err
	}
	defer src.Close()
	if cmd == "validate" {
		options := fig.CompatibilityOptions{Large: large}
		profile := "static"
		var roots []fig.ID
		if *idText != "" {
			id, e := fig.ParseID(*idText)
			if e != nil {
				return agentErr("invalid_arguments", e)
			}
			roots = append(roots, id)
		}
		if len(fonts) > 0 {
			if !nativeBuild {
				return agentErr("unsupported", errors.New("validation --font requires a gofig_native build"))
			}
			renderer, e := render.NewRenderer(fonts)
			if e != nil {
				return e
			}
			defer renderer.Close()
			options.Renderer = renderer
			profile = "native-drawing"
		}
		if large {
			profile = "large-" + profile
		}
		if e := doc.CheckCompatibilityWithOptions(ctx, options, roots...); e != nil {
			return agentErr("compatibility_failed", e)
		}
		result := map[string]any{"schemaVersion": 1, "ok": true, "nodeCount": doc.NodeCount(), "validationProfile": profile}
		if len(roots) > 0 {
			result["rootID"] = roots[0].String()
		}
		return writeJSON(out, result)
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

type operation = operations.Operation
type operationBatch = operations.Batch

func opOptions() operations.Options {
	return operations.Options{DefaultFont: defaultComposeFont, LoadImage: func(ctx context.Context, ref string) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return fileBytes(ref, maxAssetBytes)
	}}
}

func wrapBatchError(err error) error {
	var detail *operations.BatchError
	if !errors.As(err, &detail) {
		return err
	}
	var index *int
	if detail.Index >= 0 {
		index = &detail.Index
	}
	return &agentError{Code: detail.Code, Message: detail.Error(), OperationIndex: index, Details: detail.Details}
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
	compact := f.Bool("compact", false, "force compact storage for any FIG size")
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
		if err := operations.Validate(op); err != nil {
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
	result, err := operations.ApplyFIG(ctx, doc, batch.Operations, opOptions())
	if err != nil {
		return wrapBatchError(err)
	}
	if *dry {
		err = doc.Write(ctx, io.Discard)
	} else {
		err = writeDocument(ctx, doc, *dest)
	}
	if err != nil {
		return err
	}
	return writeJSON(out, map[string]any{"schemaVersion": 1, "ok": true, "dryRun": *dry, "output": *dest, "targetIDs": result.TargetIDs, "refs": result.Refs})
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
	compact := f.Bool("compact", false, "force compact storage for any FIG size")
	input := f.String("input", "", "source FIG")
	idText := f.String("id", "", "node ID")
	dest := f.String("output", "", "new PNG")
	backend := f.String("backend", "auto", "auto, skia or raster (native/pure aliases supported)")
	projection := f.String("projection", "auto", "auto, direct or fig (native source projection)")
	shapeText := f.Bool("shape-text", false, "use OpenType shaping with raster and explicit fonts")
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
	if *projection != "auto" && *projection != "direct" && *projection != "fig" {
		return agentErr("invalid_arguments", errors.New("unknown projection"))
	}
	switch *backend {
	case "auto":
		*backend = defaultBackend()
		if *shapeText {
			*backend = "raster"
		}
	case "native":
		*backend = "skia"
	case "pure":
		*backend = "raster"
	}
	if *backend != "skia" && *backend != "raster" {
		return agentErr("invalid_arguments", errors.New("unknown render backend"))
	}
	if *shapeText && (*backend != "raster" || len(fonts) == 0) {
		return agentErr("invalid_arguments", errors.New("shape-text requires raster backend and explicit --font"))
	}
	if *backend == "skia" && !nativeBuild {
		return render.ErrUnavailable
	}
	if *dest == "" || *idText == "" || *w <= 0 || *h <= 0 || math.IsInf(*w, 0) || math.IsInf(*h, 0) || *pw < 1 || *ph < 1 || *pw > 4096 || *ph > 4096 {
		return errors.New("render requires explicit viewport, node ID and output PNG")
	}
	if nativePath(*input) {
		if *compact {
			return agentErr("invalid_arguments", errors.New("--compact is a FIG-only option"))
		}
		return renderNative(ctx, *input, *idText, *dest, fig.Viewport{Bounds: fig.Bounds{X: float32(*x), Y: float32(*y), Width: float32(*w), Height: float32(*h)}, Width: *pw, Height: *ph}, fonts, *backend, *projection, *shapeText, out)
	}
	if *projection == "direct" {
		return agentErr("invalid_arguments", errors.New("direct projection requires independent native input"))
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
	vp := fig.Viewport{Bounds: fig.Bounds{X: float32(*x), Y: float32(*y), Width: float32(*w), Height: float32(*h)}, Width: *pw, Height: *ph}
	png, err := renderWithBackend(ctx, *backend, fonts, *shapeText, func(r *render.Renderer) (render.Frame, error) {
		if r == nil {
			return doc.Preview(ctx, id, vp)
		}
		return doc.PreviewWithRenderer(ctx, id, vp, r)
	})
	if err != nil {
		return err
	}
	if err := publishFile(*dest, func(w io.Writer) error { _, e := w.Write(png); return e }); err != nil {
		return err
	}
	return writeJSON(out, map[string]any{"schemaVersion": 1, "ok": true, "output": *dest, "backend": *backend})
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
