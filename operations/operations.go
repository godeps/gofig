// Package operations exposes the versioned CLI editing protocol as a Go API.
// Hosts resolve asset references; the library does not open paths or contact
// a network. A batch applies atomically to one document.
package operations

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/godeps/gofig"
	"github.com/godeps/gofig/design"
	"github.com/godeps/gofig/design/figadapter"
)

//go:embed operations.schema.json
var schema []byte

// Schema returns the version 1 JSON schema used by the CLI and SDK.
func Schema() []byte { return slices.Clone(schema) }

// Names lists the supported version 1 operations in stable order.
func Names() []string {
	return []string{"add", "rename", "set-text", "resize", "set-position", "set-fill", "set-typography", "reparent", "delete", "replace-image", "set-appearance", "set-layout", "set-variables", "set-bindings", "set-component", "set-text-format", "set-variable-modes", "set-paints", "set-vector"}
}

const MaxOps = 10000
const MaxAssetBytes = 64 << 20

var ErrUnsupported = errors.New("unsupported operation")
var ErrResourceLimit = errors.New("resource limit")

type Options struct {
	DefaultFont func() string
	LoadImage   func(context.Context, string) ([]byte, error)
}

func (o Options) font() string {
	if o.DefaultFont != nil {
		return o.DefaultFont()
	}
	return "Noto Sans SC"
}
func (o Options) image(ctx context.Context, ref string) ([]byte, error) {
	if o.LoadImage == nil {
		return nil, errors.New("asset resolver required")
	}
	return o.LoadImage(ctx, ref)
}
func boundedOptions(o Options) Options {
	if o.DefaultFont != nil {
		loadFont := o.DefaultFont
		cached := false
		var family string
		o.DefaultFont = func() string {
			if !cached {
				family = loadFont()
				cached = true
			}
			return family
		}
	}
	load := o.LoadImage
	if load == nil {
		return o
	}
	var total int64
	o.LoadImage = func(ctx context.Context, ref string) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		b, err := load(ctx, ref)
		if err != nil {
			return nil, err
		}
		if len(b) == 0 || len(b) > MaxAssetBytes || total+int64(len(b)) > design.MaxTotalAssetBytes {
			return nil, ErrResourceLimit
		}
		total += int64(len(b))
		return b, nil
	}
	return o
}

// BatchError identifies the failed step; no changes are committed.
type BatchError struct {
	Code    string
	Index   int
	Cause   error
	Details any
}

func (e *BatchError) Error() string { return e.Cause.Error() }
func (e *BatchError) Unwrap() error { return e.Cause }

type Result struct {
	TargetIDs []string
	Refs      map[string]string
}

func validateBatch(ops []Operation) error {
	if len(ops) == 0 || len(ops) > MaxOps {
		return &BatchError{Code: "invalid_arguments", Index: -1, Cause: errors.New("invalid operation count")}
	}
	for i, o := range ops {
		if err := Validate(o); err != nil {
			return &BatchError{Code: "invalid_arguments", Index: i, Cause: err}
		}
	}
	return nil
}
func operationError(i int, e error) error {
	code := "operation_failed"
	if errors.Is(e, ErrUnsupported) {
		code = "unsupported"
	}
	if errors.Is(e, ErrResourceLimit) {
		code = "resource_limit"
	}
	if errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) {
		code = "cancelled"
	}
	return &BatchError{Code: code, Index: i, Cause: e}
}

// ApplyFIG applies validated operations in a single FIG edit transaction.
// The caller verifies an input file revision before calling this function.
func ApplyFIG(ctx context.Context, d *fig.Document, ops []Operation, opts Options) (Result, error) {
	if d == nil {
		return Result{}, errors.New("document required")
	}
	if err := validateBatch(ops); err != nil {
		return Result{}, err
	}
	opts = boundedOptions(opts)
	refs := map[string]fig.ID{}
	result := Result{TargetIDs: make([]string, 0, len(ops)), Refs: map[string]string{}}
	err := d.Edit(func(draft *fig.Document) error {
		for i, o := range ops {
			if err := ctx.Err(); err != nil {
				return err
			}
			id, err := executeOperation(ctx, draft, o, refs, opts)
			if err != nil {
				return operationError(i, err)
			}
			result.TargetIDs = append(result.TargetIDs, id.String())
		}
		return ctx.Err()
	})
	if err != nil {
		return Result{}, err
	}
	for k, v := range refs {
		result.Refs[k] = v.String()
	}
	return result, nil
}

// ApplyNative applies the same editing protocol to a GoFig document. For
// compatibility-backed files it verifies the derived FIG before committing.
func ApplyNative(ctx context.Context, d *design.Document, ops []Operation, opts Options) (Result, error) {
	if d == nil {
		return Result{}, errors.New("document required")
	}
	if err := validateBatch(ops); err != nil {
		return Result{}, err
	}
	opts = boundedOptions(opts)
	result := Result{TargetIDs: make([]string, 0, len(ops)), Refs: map[string]string{}}
	err := d.Edit(ctx, func(draft *design.Document) error {
		for i, o := range ops {
			if err := ctx.Err(); err != nil {
				return err
			}
			id, err := nativeOp(ctx, draft, o, result.Refs, opts)
			if err != nil {
				return operationError(i, err)
			}
			result.TargetIDs = append(result.TargetIDs, id)
		}
		if draft.HasCompatibility() {
			if _, report, err := figadapter.Project(ctx, draft, false); err != nil {
				return &BatchError{Code: "compatibility_failed", Index: -1, Cause: err, Details: report}
			}
		}
		return ctx.Err()
	})
	if err != nil {
		return Result{}, err
	}
	return result, nil
}

type Operation struct {
	Op            string                `json:"op"`
	ID            string                `json:"id,omitempty"`
	Ref           string                `json:"ref,omitempty"`
	Parent        string                `json:"parent,omitempty"`
	Kind          string                `json:"type,omitempty"`
	Name          *string               `json:"name,omitempty"`
	Text          *string               `json:"text,omitempty"`
	X             *float32              `json:"x,omitempty"`
	Y             *float32              `json:"y,omitempty"`
	Width         *float32              `json:"width,omitempty"`
	Height        *float32              `json:"height,omitempty"`
	Color         *design.Color         `json:"color,omitempty"`
	Font          string                `json:"font,omitempty"`
	FontStyle     string                `json:"fontStyle,omitempty"`
	FontSize      *float32              `json:"fontSize,omitempty"`
	FontWeight    *float32              `json:"fontWeight,omitempty"`
	Image         string                `json:"image,omitempty"`
	Appearance    *design.Appearance    `json:"appearance,omitempty"`
	Layout        *design.NativeLayout  `json:"layout,omitempty"`
	Variables     *design.Variables     `json:"variables,omitempty"`
	VariableModes *design.VariableModes `json:"variableModes,omitempty"`
	Bindings      *design.Bindings      `json:"bindings,omitempty"`
	Component     *design.Component     `json:"component,omitempty"`
	Typography    *design.Typography    `json:"typography,omitempty"`
	Paints        *design.PaintStyle    `json:"paints,omitempty"`
	Vector        *design.Vector        `json:"vector,omitempty"`
}
type Batch struct {
	SchemaVersion    int         `json:"schemaVersion"`
	ExpectedRevision string      `json:"expectedRevision,omitempty"`
	Operations       []Operation `json:"operations"`
}

func resolveID(d figEditor, value string, refs map[string]fig.ID) (fig.ID, error) {
	if value == "$page" {
		pages := d.Pages()
		if len(pages) == 0 {
			return fig.ID{}, errors.New("no page available")
		}
		return pages[0], nil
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
func executeOperation(ctx context.Context, d figEditor, o Operation, refs map[string]fig.ID, opts Options) (fig.ID, error) {
	if o.Paints != nil || o.Vector != nil || o.Op == "set-paints" || o.Op == "set-vector" || o.Appearance != nil || o.Op == "set-appearance" || o.Layout != nil || o.Variables != nil || o.VariableModes != nil || o.Bindings != nil || o.Component != nil || o.Typography != nil || o.Op == "set-text-format" || o.Op == "set-layout" || o.Op == "set-variables" || o.Op == "set-variable-modes" || o.Op == "set-bindings" || o.Op == "set-component" {
		return fig.ID{}, fmt.Errorf("%w: native resources require independent native document", ErrUnsupported)
	}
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
			spec.Image, e = opts.image(ctx, o.Image)
			if e != nil {
				return fig.ID{}, e
			}
		}
		if o.Kind == "TEXT" {
			if spec.FontFamily == "" {
				spec.FontFamily = opts.font()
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
		data, err := opts.image(ctx, o.Image)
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
		e = fmt.Errorf("%w: %s", ErrUnsupported, o.Op)
	}
	return id, e
}

func resolveNative(d *design.Document, ref string, refs map[string]string) (string, error) {
	if ref == "$page" {
		pages := d.Pages()
		if len(pages) == 0 {
			return "", errors.New("no page available")
		}
		return pages[0].ID, nil
	}
	if strings.HasPrefix(ref, "$") {
		id, ok := refs[ref[1:]]
		if !ok {
			return "", errors.New("unknown temporary reference")
		}
		return id, nil
	}
	if _, ok := d.Node(ref); !ok {
		return "", errors.New("native node not found")
	}
	return ref, nil
}
func nativeOp(ctx context.Context, d *design.Document, o Operation, refs map[string]string, opts Options) (string, error) {
	if o.Op == "add" {
		parent := ""
		var e error
		if o.Kind != "PAGE" {
			parent, e = resolveNative(d, o.Parent, refs)
			if e != nil {
				return "", e
			}
			if o.Width == nil || o.Height == nil {
				return "", errors.New("add requires width and height")
			}
		} else if o.Parent != "" {
			return "", errors.New("page cannot have parent")
		}
		if o.Ref != "" {
			if strings.HasPrefix(o.Ref, "$") || o.Ref == "page" {
				return "", errors.New("invalid temporary reference")
			}
			if _, ok := refs[o.Ref]; ok {
				return "", errors.New("duplicate reference")
			}
		}
		n := design.Node{Type: o.Kind, Parent: parent, Name: str(o.Name), X: number(o.X, 0), Y: number(o.Y, 0), Width: number(o.Width, 0), Height: number(o.Height, 0)}
		if o.Kind == "TEXT" {
			n.Text, n.Font, n.FontStyle, n.FontSize = str(o.Text), o.Font, o.FontStyle, number(o.FontSize, 16)
			if n.Font == "" {
				n.Font = opts.font()
			}
			if n.FontStyle == "" {
				n.FontStyle = "Regular"
			}
		}
		if o.Color != nil {
			n.Fill = &design.Color{R: o.Color.R, G: o.Color.G, B: o.Color.B, A: o.Color.A}
		}
		if o.Image != "" {
			b, e := opts.image(ctx, o.Image)
			if e != nil {
				return "", e
			}
			n.Image, e = d.AddAsset(b)
			if e != nil {
				return "", e
			}
		}
		if o.Paints != nil || o.Vector != nil {
			if d.HasCompatibility() {
				return "", fmt.Errorf("%w: independent vector and paint authoring requires native data", ErrUnsupported)
			}
			if o.Vector != nil {
				if e := n.SetVector(*o.Vector); e != nil {
					return "", e
				}
			}
			if o.Paints != nil {
				if e := n.SetPaintStyle(*o.Paints); e != nil {
					return "", e
				}
			}
		}
		if o.Appearance != nil {
			if d.HasCompatibility() {
				return "", fmt.Errorf("%w: appearance requires independent native document", ErrUnsupported)
			}
			if e := n.SetAppearance(*o.Appearance); e != nil {
				return "", e
			}
		}
		if o.Layout != nil || o.Variables != nil || o.VariableModes != nil || o.Bindings != nil || o.Component != nil || o.Typography != nil {
			if d.HasCompatibility() {
				return "", fmt.Errorf("%w: native resources require independent document", ErrUnsupported)
			}
			if o.Layout != nil {
				if e := n.SetNativeLayout(*o.Layout); e != nil {
					return "", e
				}
			}
			if o.Variables != nil {
				if e := n.SetVariables(*o.Variables); e != nil {
					return "", e
				}
			}
			if o.VariableModes != nil {
				if e := n.SetVariableModes(*o.VariableModes); e != nil {
					return "", e
				}
			}

			if o.Bindings != nil {
				if e := n.SetBindings(*o.Bindings); e != nil {
					return "", e
				}
			}
			if o.Component != nil {
				if e := n.SetComponent(*o.Component); e != nil {
					return "", e
				}
			}
			if o.Typography != nil {
				if e := n.SetTypography(*o.Typography); e != nil {
					return "", e
				}
			}

		}
		id, e := d.Add(n)
		if e == nil && o.Ref != "" {
			refs[o.Ref] = id
		}
		return id, e
	}
	id, e := resolveNative(d, o.ID, refs)
	if e != nil {
		return "", e
	}
	n, _ := d.Node(id)
	switch o.Op {
	case "rename":
		if o.Name == nil {
			return id, errors.New("rename requires name")
		}
		n.Name = *o.Name
	case "set-text":
		if o.Text == nil || n.Type != "TEXT" {
			return id, errors.New("set-text requires text layer and text")
		}
		n.Text = *o.Text
	case "resize":
		if o.Width == nil && o.Height == nil {
			return id, errors.New("resize requires dimension")
		}
		n.Width, n.Height = number(o.Width, n.Width), number(o.Height, n.Height)
	case "set-position":
		if o.X == nil && o.Y == nil {
			return id, errors.New("position requires x or y")
		}
		n.X, n.Y = number(o.X, n.X), number(o.Y, n.Y)
	case "set-fill":
		if o.Color == nil {
			return id, errors.New("set-fill requires color")
		}
		appearance, e := n.Appearance()
		if e != nil {
			return id, e
		}
		if n.Extensions[design.PaintExtension] != nil {
			p, err := n.PaintStyle()
			if err != nil {
				return id, err
			}
			p.Fills = nil
			if err = n.SetPaintStyle(p); err != nil {
				return id, err
			}
		}
		n.Fill = &design.Color{R: o.Color.R, G: o.Color.G, B: o.Color.B, A: o.Color.A}
		n.Image = ""
		appearance.ImageMode = ""
		appearance.Crop = nil
		if e := n.SetAppearance(appearance); e != nil {
			return id, e
		}
	case "set-paints", "set-vector":
		if d.HasCompatibility() {
			return id, fmt.Errorf("%w: independent vector and paint authoring requires native data", ErrUnsupported)
		}
		if o.Op == "set-paints" {
			if o.Paints == nil {
				return id, errors.New("paints required")
			}
			e = n.SetPaintStyle(*o.Paints)
		} else {
			if o.Vector == nil {
				return id, errors.New("vector required")
			}
			e = n.SetVector(*o.Vector)
		}
		if e != nil {
			return id, e
		}
	case "set-layout", "set-variables", "set-bindings", "set-component", "set-text-format", "set-variable-modes":
		if d.HasCompatibility() {
			return id, fmt.Errorf("%w: native resource edit requires independent document", ErrUnsupported)
		}
		switch o.Op {
		case "set-layout":
			if o.Layout == nil {
				return id, errors.New("layout required")
			}
			e = n.SetNativeLayout(*o.Layout)
		case "set-variables":
			if o.Variables == nil {
				return id, errors.New("variables required")
			}
			e = n.SetVariables(*o.Variables)
		case "set-variable-modes":
			if o.VariableModes == nil {
				return id, errors.New("variableModes required")
			}
			e = n.SetVariableModes(*o.VariableModes)

		case "set-bindings":
			if o.Bindings == nil {
				return id, errors.New("bindings required")
			}
			e = n.SetBindings(*o.Bindings)
		case "set-component":
			if o.Component == nil {
				return id, errors.New("component required")
			}
			e = n.SetComponent(*o.Component)
		case "set-text-format":
			if o.Typography == nil {
				return id, errors.New("typography required")
			}
			e = n.SetTypography(*o.Typography)

		}
		if e != nil {
			return id, e
		}
	case "set-appearance":
		if d.HasCompatibility() {
			return id, fmt.Errorf("%w: appearance requires independent native document", ErrUnsupported)
		}
		if o.Appearance == nil {
			return id, errors.New("appearance required")
		}
		return id, d.SetAppearance(id, *o.Appearance)
	case "replace-image":
		if n.Extensions[design.PaintExtension] != nil {
			return id, fmt.Errorf("%w: clear advanced paint style before replacing image", ErrUnsupported)
		}
		if o.Image == "" || n.Type != "RECTANGLE" {
			return id, errors.New("replace-image requires rectangle and image")
		}
		data, e := opts.image(ctx, o.Image)
		if e != nil {
			return id, e
		}
		n.Image, e = d.AddAsset(data)
		if e != nil {
			return id, e
		}
		n.Fill = nil
	case "set-typography":
		if n.Type != "TEXT" || o.FontSize == nil || o.FontWeight != nil {
			return id, fmt.Errorf("%w: native typography v1 supports font size; weight not mapped", ErrUnsupported)
		}
		n.FontSize = *o.FontSize
	case "delete":
		return id, d.Delete(id)
	case "reparent":
		parent, e := resolveNative(d, o.Parent, refs)
		if e != nil {
			return id, e
		}
		return id, d.Reparent(id, parent)
	default:
		return id, fmt.Errorf("%w: native operation %q", ErrUnsupported, o.Op)
	}
	return id, d.Update(n)
}
func Validate(o Operation) error {
	allowed := map[string][]string{
		"add":    {"ref", "parent", "type", "name", "text", "x", "y", "width", "height", "color", "font", "fontStyle", "fontSize", "image", "appearance", "layout", "variables", "variableModes", "bindings", "component", "typography", "paints", "vector"},
		"rename": {"id", "name"}, "set-text": {"id", "text"}, "resize": {"id", "width", "height"},
		"set-position": {"id", "x", "y"}, "set-fill": {"id", "color"}, "replace-image": {"id", "image"},
		"set-typography": {"id", "fontSize", "fontWeight"}, "reparent": {"id", "parent"}, "delete": {"id"},
		"set-appearance": {"id", "appearance"},
		"set-layout":     {"id", "layout"}, "set-variables": {"id", "variables"}, "set-variable-modes": {"id", "variableModes"}, "set-bindings": {"id", "bindings"}, "set-component": {"id", "component"}, "set-text-format": {"id", "typography"}, "set-paints": {"id", "paints"}, "set-vector": {"id", "vector"},
	}
	fields, ok := allowed[o.Op]
	if !ok {
		return fmt.Errorf("unknown operation %q", o.Op)
	}
	present := map[string]bool{"id": o.ID != "", "ref": o.Ref != "", "parent": o.Parent != "", "type": o.Kind != "", "name": o.Name != nil, "text": o.Text != nil, "x": o.X != nil, "y": o.Y != nil, "width": o.Width != nil, "height": o.Height != nil, "color": o.Color != nil, "font": o.Font != "", "fontStyle": o.FontStyle != "", "fontSize": o.FontSize != nil, "fontWeight": o.FontWeight != nil, "image": o.Image != "", "appearance": o.Appearance != nil, "layout": o.Layout != nil, "variables": o.Variables != nil, "variableModes": o.VariableModes != nil, "bindings": o.Bindings != nil, "component": o.Component != nil, "typography": o.Typography != nil, "paints": o.Paints != nil, "vector": o.Vector != nil}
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
		if o.Color != nil && o.Paints != nil && len(o.Paints.Fills) != 0 {
			return errors.New("color and advanced fills cannot be supplied together")
		}
		if o.Image != "" && (o.Kind != "RECTANGLE" || o.Color != nil) {
			return errors.New("image requires a rectangle without solid fill")
		}
		return nil
	}
	if o.ID == "" {
		return errors.New("operation requires id")
	}
	for op, field := range map[string]string{"set-appearance": "appearance", "set-layout": "layout", "set-variables": "variables", "set-variable-modes": "variableModes", "set-bindings": "bindings", "set-component": "component", "set-text-format": "typography", "set-paints": "paints", "set-vector": "vector"} {
		if o.Op == op && !present[field] {
			return fmt.Errorf("%s required", field)
		}
	}
	return nil
}
