// Package figadapter maps the initial GoFig semantic model to FIG. The
// capability matrix is intentionally conservative: unsupported source data is
// reported, and loss requires an explicit opt-in.
package figadapter

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
	"github.com/godeps/gofig/design"
)

type Loss struct {
	NodeID string `json:"nodeId,omitempty"`
	Field  string `json:"field"`
	Reason string `json:"reason"`
}
type Report struct {
	resolved           map[string]string
	SourcePreserved    bool              `json:"sourcePreserved,omitempty"`
	EditScope          string            `json:"editScope,omitempty"`
	SourceRecordCount  int               `json:"sourceRecordCount,omitempty"`
	ProjectedNodeCount int               `json:"projectedNodeCount,omitempty"`
	MappingTruncated   bool              `json:"mappingTruncated,omitempty"`
	LossCount          int               `json:"lossCount"`
	Truncated          bool              `json:"truncated,omitempty"`
	Losses             []Loss            `json:"losses"`
	IDMapping          map[string]string `json:"idMapping"`
}

var ErrLoss = errors.New("conversion cannot preserve all source fields")

func (r *Report) add(id, field, reason string) {
	r.LossCount++
	if len(r.Losses) < 10000 {
		r.Losses = append(r.Losses, Loss{id, field, reason})
	} else {
		r.Truncated = true
	}
}

// Project creates a derived FIG model in memory. The GoFig model remains
// authoritative and no temporary FIG file is needed.
func Project(ctx context.Context, source *design.Document, allowLoss bool) (*codec.Document, Report, error) {
	report := Report{Losses: []Loss{}, IDMapping: map[string]string{}}
	if source == nil {
		return nil, report, errors.New("document required")
	}
	if source.HasCompatibility() {
		if e := source.Validate(ctx); e != nil {
			return nil, report, e
		}
		return projectPreserving(ctx, source)
	}
	view, e := source.ResolveNative(ctx)
	if e != nil {
		return nil, report, e
	}
	var components *literalComponentPlan
	var variables *literalVariablesPlan
	losses := view.Losses()
	for _, loss := range losses {
		if loss.Extension == design.ComponentExtension {
			components, e = planLiteralComponents(ctx, source, view)
			if e != nil {
				return nil, report, e
			}
			break
		}
	}
	for _, loss := range losses {
		if loss.Extension == design.VariablesExtension || loss.Extension == design.VariableModesExtension || loss.Extension == design.BindingsExtension {
			variables, e = planLiteralVariables(ctx, source, view)
			if e != nil {
				return nil, report, e
			}
			break
		}
	}
	for _, loss := range losses {
		if variables != nil && (loss.Extension == design.VariablesExtension || loss.Extension == design.VariableModesExtension || loss.Extension == design.BindingsExtension) {
			continue
		}
		if components != nil && loss.Extension == design.ComponentExtension {
			continue
		}
		report.add(loss.NodeID, "extensions."+loss.Extension, "native resource will be materialized as independent FIG layers or values")
	}
	if report.LossCount > 0 && !allowLoss {
		return nil, report, ErrLoss
	}
	index := view.ChildIndex()
	if components != nil {
		index = components.index
	}
	pages := index[""]
	out, e := codec.NewDocument(ctx, pages[0].Name)
	if e != nil {
		return nil, report, e
	}
	var walk func(string, codec.ID) error
	walk = func(parent string, target codec.ID) error {
		for _, n := range index[parent] {
			if e := ctx.Err(); e != nil {
				return e
			}
			for key := range n.Extensions {
				if key != "figOrigin" && key != design.AppearanceExtension && key != design.LayoutExtension && key != design.TypographyExtension && key != design.PaintExtension && key != design.VectorExtension {
					report.add(n.ID, "extensions."+key, "not mapped to FIG")
				}
			}
			spec := codec.LayerSpec{Parent: target, Kind: n.Type, Name: n.Name, Bounds: codec.Bounds{X: n.X, Y: n.Y, Width: n.Width, Height: n.Height}, Text: n.Text, FontFamily: n.Font, FontStyle: n.FontStyle, FontSize: n.FontSize}
			if n.Fill != nil {
				spec.Solid = &codec.Color{R: n.Fill.R, G: n.Fill.G, B: n.Fill.B, A: n.Fill.A}
			}
			if n.Image != "" {
				spec.Image, _ = source.Asset(n.Image)
			}
			if n.Type == "VECTOR" {
				v, e := n.Vector()
				if e != nil {
					return e
				}
				spec.Vector = v.CodecNetwork(n.Width, n.Height)
			}
			if n.Extensions[design.PaintExtension] != nil {
				style, e := n.PaintStyle()
				if e != nil {
					return e
				}
				for _, p := range style.Fills {
					spec.Visual.Fills = append(spec.Visual.Fills, p.CodecPaint())
				}
				if st := style.Stroke; st != nil {
					spec.Visual.Stroke = &codec.LayerStroke{Weight: st.Width, Align: st.Align, Join: "MITER"}
					spec.Visual.Strokes = []codec.LayerPaint{(design.Paint{Kind: "SOLID", Color: &st.Color}).CodecPaint()}
				}
			}
			layout, e := n.NativeLayout()
			if e != nil {
				return e
			}
			if layout.Stack != nil {
				st := layout.Stack
				primary, counter := "FIXED", "FIXED"
				main, cross := st.HugWidth, st.HugHeight
				if st.Direction == "VERTICAL" {
					main, cross = cross, main
				}
				if main {
					primary = "RESIZE_TO_FIT"
				}
				if cross {
					counter = "RESIZE_TO_FIT"
				}
				spec.Layout.Stack = &codec.StackLayout{Direction: st.Direction, PrimarySize: primary, CounterSize: counter, Gap: st.Gap, Padding: st.Padding, Justify: st.Justify, Align: st.Align, Wrap: st.Wrap, CrossGap: st.CrossGap}
				if st.RTL {
					spec.Layout.Stack.Flow = "RTL"
				}
				if st.DistributeLines {
					spec.Layout.Stack.AlignContent = "SPACE_BETWEEN"
				}
			}
			if layout.Grid != nil {
				g := layout.Grid.CodecLayout()
				spec.Layout.Grid = &g
			}
			if parentNode, ok := view.Node(parent); ok && !layout.Absolute {
				pl, e := parentNode.NativeLayout()
				if e != nil {
					return e
				}
				if pl.Grid != nil {
					cell := codec.GridCell{}
					if layout.Cell != nil {
						cell = layout.Cell.CodecCell()
					}
					spec.Layout.GridCell = &cell
				}
			}
			spec.Layout.Absolute, spec.Layout.Grow, spec.Layout.Align = layout.Absolute, layout.Grow, layout.AlignSelf
			if layout.Stretch {
				spec.Layout.Align = "STRETCH"
			}
			appearance, e := n.Appearance()
			if e != nil {
				return e
			}
			spec.Radius, spec.Opacity, spec.Clips = appearance.Radius, appearance.Opacity, appearance.ClipContent
			if appearance.Hidden {
				visible := false
				spec.Visual.Visible = &visible
			}
			typography, e := n.Typography()
			if e != nil {
				return e
			}
			if n.Extensions[design.TypographyExtension] != nil {
				if e := strictFIGTypography(typography); e != nil {
					return fmt.Errorf("node %s: %w", n.ID, e)
				}
				spec.Typography = codecTypography(typography)
			}
			if variables != nil {
				if e := variables.prepare(ctx, n, &spec); e != nil {
					return e
				}
			}
			id, e := out.AddLayer(ctx, spec)
			if e != nil {
				return fmt.Errorf("native node %s: %w", n.ID, e)
			}
			if len(typography.Runs) > 0 {
				if err := exportTextRuns(ctx, out, id, n.Text, typography); err != nil {
					return err
				}
			}
			if n.Image != "" && appearance.ImageMode != "" && appearance.ImageMode != "cover" {
				if e := out.SetImageLayout(ctx, id, spec.Image, codec.ImageLayout{Fit: appearance.ImageMode, Crop: appearance.Crop}); e != nil {
					return fmt.Errorf("native bitmap %s: %w", n.ID, e)
				}
			}
			report.IDMapping[n.ID] = id.String()
			if e = walk(n.ID, id); e != nil {
				return e
			}
		}
		return nil
	}
	for i, p := range pages {
		id := out.Pages()[0]
		if i > 0 {
			id, e = out.AddPage(ctx, p.Name)
			if e != nil {
				return nil, report, e
			}
		}
		for key := range p.Extensions {
			if key != "figOrigin" {
				report.add(p.ID, "extensions."+key, "not mapped to FIG")
			}
		}
		report.IDMapping[p.ID] = id.String()
		if variables == nil {
			if e = walk(p.ID, id); e != nil {
				return nil, report, e
			}
		}
	}
	if variables != nil {
		if e := variables.write(ctx, out, report.IDMapping); e != nil {
			return nil, report, e
		}
		for _, p := range pages {
			id, e := codec.ParseID(report.IDMapping[p.ID])
			if e != nil {
				return nil, report, e
			}
			if e = walk(p.ID, id); e != nil {
				return nil, report, e
			}
		}
	}

	if components != nil {
		if e := components.write(ctx, out, report.IDMapping); e != nil {
			return nil, report, e
		}
	}
	if len(report.Losses) > 0 && !allowLoss {
		return nil, report, ErrLoss
	}
	return out, report, nil
}
func identity(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:16])
}
func allowedFields(ctx context.Context, source *codec.Document, id codec.ID, report *Report, mapped map[string]bool) error {
	basic := map[string]bool{"guid": true, "phase": true, "type": true, "name": true, "visible": true, "parentIndex": true, "size": true, "transform": true, "fontSize": true}
	n, _ := source.Node(id)
	if n.Kind == "INSTANCE" {
		return nil
	}
	return source.VisitFields(ctx, id, func(f *kiwi.Field, raw []byte) error {
		if mapped[f.Name] {
			return nil
		}
		if n.Kind != "DOCUMENT" && n.Kind != "CANVAS" {
			switch f.Name {
			case "opacity", "cornerRadius", "frameMaskDisabled",
				"stackMode", "stackPrimarySizing", "stackCounterSizing", "stackJustify", "stackCounterAlign",
				"stackSpacing", "stackVerticalPadding", "stackPaddingRight", "stackPaddingBottom", "stackHorizontalPadding", "stackPadding",
				"stackChildPrimaryGrow", "stackChildAlignSelf", "stackPositioning", "stackCounterSpacing", "stackCounterAlignContent":
				return nil
			case "stackWrap":
				v, e := f.DecodeValue(ctx, raw, 512)
				if e != nil {
					return e
				}
				if v != "WRAP" && v != "NO_WRAP" {
					report.add(id.String(), f.Name, "unsupported wrapping mode")
				}
				return nil
			}
		}
		if basic[f.Name] {
			return nil
		}
		checkRecord := func(field *kiwi.Field, raw []byte, allowed map[string]bool) error {
			def := field.RecordDefinition()
			if def == nil {
				return errors.New("expected record")
			}
			return def.Visit(ctx, raw, func(sub *kiwi.Field, _ []byte) error {
				if !allowed[sub.Name] {
					report.add(id.String(), f.Name+"."+sub.Name, "unmapped nested field")
				}
				return nil
			})
		}
		if strings.HasPrefix(f.Name, "grid") {
			containerField := false
			childField := false
			switch f.Name {
			case "gridColumnGap", "gridRowGap", "gridColumns", "gridRows", "gridColumnsSizing", "gridRowsSizing", "gridAutoTracks":
				containerField = true
			case "gridColumnAnchor", "gridRowAnchor", "gridColumnSpan", "gridRowSpan", "gridChildHorizontalAlign", "gridChildVerticalAlign":
				childField = true
			}
			parentNode, hasParent := source.Node(n.Parent)
			if containerField && n.Stack.Direction == "GRID" || childField && hasParent && parentNode.Stack.Direction == "GRID" && !n.LayoutAbsolute {
				value, e := f.DecodeValue(ctx, raw, 65536)
				if e != nil {
					return e
				}
				if literalGridRecord(f.Name, value) {
					return nil
				}
			}
			report.add(id.String(), f.Name, "unmapped grid declaration")
			return nil
		}
		if n.Kind == "FRAME" && f.Name == "pluginData" {
			return f.VisitRecords(ctx, raw, func(def *kiwi.Definition, record []byte) error {
				fields := map[string]any{}
				if e := def.Visit(ctx, record, func(sub *kiwi.Field, b []byte) error {
					v, e := sub.DecodeValue(ctx, b, 65536)
					if e != nil {
						return e
					}
					fields[sub.Name] = v
					return nil
				}); e != nil {
					return e
				}
				if !onlyKeys(fields, "pluginID", "key", "value") || fields["pluginID"] != "open-pencil" || fields["key"] != "layoutDirection" || (fields["value"] != "LTR" && fields["value"] != "RTL" && fields["value"] != "AUTO") {
					report.add(id.String(), "pluginData", "unsupported layout plugin record")
				}
				return nil
			})
		}
		if n.Kind == "TEXT" {
			switch f.Name {
			case "textAlignHorizontal", "textAlignVertical", "textAutoResize", "textDecoration", "textCase", "paragraphSpacing":
				return nil
			case "lineHeight", "letterSpacing", "fontVariations":
				value, e := f.DecodeValue(ctx, raw, 1<<20)
				if e != nil {
					return e
				}
				if (f.Name == "fontVariations" && literalAxes(value)) || (f.Name != "fontVariations" && literalTextLength(value)) {
					return nil
				}
				report.add(id.String(), f.Name, "unsupported text length or axis record")
				return nil
			case "pluginData":
				return f.VisitRecords(ctx, raw, func(def *kiwi.Definition, record []byte) error {
					fields := map[string]any{}
					if e := def.Visit(ctx, record, func(sub *kiwi.Field, b []byte) error {
						v, e := sub.DecodeValue(ctx, b, 65536)
						if e != nil {
							return e
						}
						fields[sub.Name] = v
						return nil
					}); e != nil {
						return e
					}
					if !onlyKeys(fields, "pluginID", "key", "value") || fields["pluginID"] != "open-pencil" || fields["key"] != "textDirection" ||
						(fields["value"] != "LTR" && fields["value"] != "RTL" && fields["value"] != "AUTO") {
						report.add(id.String(), "pluginData", "unsupported plugin record")
					}
					return nil
				})
			default:
				if codec.IsFontFeatureField(f.Name) {
					v, e := f.DecodeValue(ctx, raw, 65536)
					if e != nil {
						return e
					}
					if !literalFontFeature(f.Name, v) {
						report.add(id.String(), f.Name, "unsupported OpenType declaration")
					}
					return nil
				}
			}
		}
		switch f.Name {
		case "textData":
			if n.Kind == "TEXT" {
				return checkRecord(f, raw, map[string]bool{"characters": true, "characterStyleIDs": true, "styleOverrideTable": true, "lines": true})
			}
			return checkRecord(f, raw, map[string]bool{"characters": true})
		case "fontName":
			return checkRecord(f, raw, map[string]bool{"family": true, "style": true, "postscript": true})
		case "vectorData", "fillGeometry":
			if n.Kind != "VECTOR" {
				report.add(id.String(), f.Name, "unmapped shape outline")
			}
			return nil
		case "strokeWeight", "strokeAlign", "strokeJoin", "strokeCap":
			strokes, e := source.Strokes(ctx, id)
			if e != nil {
				return e
			}
			if (n.Kind != "FRAME" && n.Kind != "RECTANGLE") || len(strokes) == 0 {
				report.add(id.String(), f.Name, "unsupported or unpainted stroke geometry")
			}
			return nil
		case "fillPaints", "strokePaints":
			return f.VisitRecords(ctx, raw, func(def *kiwi.Definition, data []byte) error {
				if e := literalPaintFields(ctx, def, data, f.Name == "strokePaints"); e != nil {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					if errors.Is(e, kiwi.ErrLimit) || errors.Is(e, io.ErrUnexpectedEOF) {
						return e
					}
					report.add(id.String(), f.Name, e.Error())
				}
				return nil
			})

		default:
			report.add(id.String(), f.Name, "unmapped FIG field")
		}
		return nil
	})
}

func nativeBitmapPlacement(p codec.Paint) (string, *[4]float32, bool) {
	if codec.CheckImagePaint(p) != nil {
		return "", nil, false
	}
	switch p.ImageMode {
	case "FILL":
		return "", nil, p.ImageTransform == nil
	case "FIT":
		return "contain", nil, p.ImageTransform == nil
	case "CROP":
		m := p.ImageTransform
		if m == nil || m[1] != 0 || m[3] != 0 || m[0] <= 0 || m[4] <= 0 || m[2] < 0 || m[5] < 0 || m[0]+m[2] > 1 || m[4]+m[5] > 1 {
			return "", nil, false
		}
		if *m == ([6]float32{1, 0, 0, 0, 1, 0}) {
			return "stretch", nil, true
		}
		return "crop", &[4]float32{m[2], m[5], m[0], m[4]}, true
	default:
		return "", nil, false
	}
}

// nativeStack maps the intentionally bounded portable subset. Unsupported
// layout declarations are kept in the compatibility-backed path.
func nativeStack(n codec.Node) (design.NativeLayout, error) {
	l := design.NativeLayout{Absolute: n.LayoutAbsolute, Grow: n.LayoutGrow}
	switch n.LayoutAlign {
	case "", "AUTO", "INHERIT":
	case "MIN", "CENTER", "MAX":
		l.AlignSelf = n.LayoutAlign
	case "STRETCH":
		l.Stretch = true
	default:
		return l, errors.New("unsupported child alignment")
	}
	s := n.Stack
	if s.Direction == "" || s.Direction == "NONE" || s.Direction == "GRID" {
		return l, nil
	}
	if n.Kind != "FRAME" || s.ReversesPaintOrder() || s.Flow != "" && s.Flow != "AUTO" && s.Flow != "LTR" && s.Flow != "RTL" || s.AlignContent != "" && s.AlignContent != "SPACE_BETWEEN" || s.State().UnsupportedReflow != "" {
		return l, errors.New("unsupported stack behavior")
	}
	if s.Direction != "HORIZONTAL" && s.Direction != "VERTICAL" {
		return l, errors.New("unsupported stack direction")
	}
	for _, axis := range []string{s.PrimarySize, s.CounterSize} {
		switch axis {
		case "", "FIXED", "RESIZE_TO_FIT", "RESIZE_TO_FIT_WITH_IMPLICIT_SIZE":
		default:
			return l, errors.New("unsupported stack sizing")
		}
	}
	main, cross := s.HugAxes()
	hw, hh := main, cross
	if s.Direction == "VERTICAL" {
		hw, hh = hh, hw
	}
	justify := s.Justify
	if justify == "SPACE_EVENLY" {
		justify = "SPACE_BETWEEN"
	}
	gap := s.Gap
	if justify == "SPACE_BETWEEN" {
		gap = 0
	}
	l.Stack = &design.Stack{Direction: s.Direction, Gap: gap, Padding: s.Padding, Justify: justify, Align: s.Align, HugWidth: hw, HugHeight: hh, Wrap: s.Wrap, CrossGap: s.CrossGap, DistributeLines: s.AlignContent == "SPACE_BETWEEN", RTL: s.Flow == "RTL"}
	if !s.Wrap {
		l.Stack.CrossGap = 0
	}
	if math.IsNaN(float64(l.Stack.CrossGap)) {
		l.Stack.CrossGap = 0
	}
	return l, nil
}

// Import converts the independently editable subset. Unsupported records are
// rejected by default; explicit lossy conversion reports all observed omissions.
func Import(ctx context.Context, source *codec.Document, sourceSHA256 string, allowLoss bool) (*design.Document, Report, error) {
	report := Report{Losses: []Loss{}, IDMapping: map[string]string{}}
	if len(sourceSHA256) != 64 {
		return nil, report, errors.New("source fingerprint required")
	}
	inv, e := source.Inventory(ctx)
	if e != nil {
		return nil, report, e
	}
	if !inv.KnownSchema {
		report.add("", "schema", "unverified external Kiwi schema: full provenance not implemented")
	}
	if inv.Kind != codec.Design {
		report.add("", "canvasKind", "FigJam not supported by native v1")
	}
	if inv.Records != inv.Nodes {
		report.add("", "sourceRecords", "non-live source records not retained")
	}
	usedBlobs := map[uint32]bool{}
	if inv.ExtraChunks > 0 {
		report.add("", "extraChunks", "extra canvas chunks not retained")
	}
	for _, f := range inv.TopFields {
		switch f {
		case "type", "sessionID", "ackID", "nodeChanges", "blobs":
		default:
			report.add("", "message."+f, "unmapped document field")
		}
	}
	for _, name := range inv.ArchiveMembers {
		if !strings.HasPrefix(name, "images/") {
			report.add("", "archive."+name, "unmapped archive member")
		}
	}
	variableImport, ve := readLiteralVariables(ctx, source, sourceSHA256)
	if ve != nil {
		if ctx.Err() != nil {
			return nil, report, ctx.Err()
		}
		if errors.Is(ve, kiwi.ErrLimit) || errors.Is(ve, io.ErrUnexpectedEOF) {
			return nil, report, ve
		}
		report.add("", "variables", ve.Error())
		variableImport = nil
	}
	var rootMapped map[string]bool
	if variableImport != nil {
		rootMapped = variableImport.rootFields
	}
	if root, ok := source.Node(source.Root()); ok {
		if e = allowedFields(ctx, source, root.ID, &report, rootMapped); e != nil {
			return nil, report, e
		}
	}
	var nodes []design.Node
	assets := map[string][]byte{}
	usedImages := map[string]bool{}
	gridChildren := map[codec.ID]codec.GridItemRecord{}
	savedInstanceBounds := map[string][2]float32{}
	var walk func(codec.ID, string, int64) error
	walk = func(id codec.ID, parent string, order int64) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		n, ok := source.Node(id)
		if !ok {
			return errors.New("missing FIG layer")
		}
		if variableImport != nil && variableImport.resources[id] {
			return nil
		}
		kind := n.Kind
		isDefinition, isInstance := kind == "SYMBOL", kind == "INSTANCE"
		if isDefinition || isInstance {
			kind = "FRAME"
		}
		if kind == "CANVAS" {
			kind = "PAGE"
			if n.Internal {
				report.add(id.String(), "internalOnly", "internal page not retained")
				return nil
			}
		}
		switch kind {
		case "PAGE", "FRAME", "GROUP", "RECTANGLE", "ELLIPSE", "TEXT", "VECTOR":
		default:
			report.add(id.String(), "type", "unsupported node/subtree: "+kind)
			return nil
		}
		var bindings design.Bindings
		var mapped map[string]bool
		if variableImport != nil {
			bindings, mapped, e = variableImport.bindings(ctx, source, n)
			if e != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				report.add(id.String(), "bindings", e.Error())
				bindings, mapped = nil, nil
			}
		}
		if e := allowedFields(ctx, source, id, &report, mapped); e != nil {
			return e
		}
		key := identity(sourceSHA256 + ":" + id.String())
		report.IDMapping[id.String()] = key
		target := design.Node{ID: key, Parent: parent, Order: order, Type: kind, Name: n.Name}
		origin, e := json.Marshal(map[string]string{"sourceSha256": sourceSHA256, "id": id.String()}, json.Deterministic(true))
		if e != nil {
			return e
		}
		target.Extensions = map[string]jsontext.Value{"figOrigin": origin}
		if kind == "PAGE" && variableImport != nil {
			if e := target.SetVariables(variableImport.pages[key]); e != nil {
				return e
			}
			if e := target.SetVariableModes(variableImport.modes[key]); e != nil {
				return e
			}
		}
		if isInstance {
			c, e := readLiteralComponent(ctx, source, n, sourceSHA256)
			if e != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if errors.Is(e, kiwi.ErrLimit) || errors.Is(e, io.ErrUnexpectedEOF) {
					return e
				}
				report.add(id.String(), "component", e.Error())
				delete(report.IDMapping, id.String())
				return nil
			}
			target.X, target.Y = n.Transform[2], n.Transform[5]
			if e = target.SetComponent(c); e != nil {
				return e
			}
			savedInstanceBounds[key] = [2]float32{n.Width, n.Height}
			nodes = append(nodes, target)
			return nil
		}
		if kind != "PAGE" {
			target.X, target.Y, target.Width, target.Height = n.Transform[2], n.Transform[5], n.Width, n.Height
			if n.Transform[0] != 1 || n.Transform[1] != 0 || n.Transform[3] != 0 || n.Transform[4] != 1 {
				report.add(id.String(), "transform", "rotation/scale/skew not mapped")
			}
			appearance := design.Appearance{Hidden: !n.Visible}
			if n.Opacity != 1 {
				opacity := n.Opacity
				appearance.Opacity = &opacity
			}
			if n.Radius != 0 {
				if (kind == "FRAME" || kind == "RECTANGLE") && !n.IndependentCorners && n.CornerSmoothing == 0 {
					appearance.Radius = n.Radius
				} else {
					report.add(id.String(), "cornerRadius", "unsupported corner geometry")
				}
			}
			if n.ClipsContent {
				if kind == "FRAME" && appearance.Radius == 0 {
					appearance.ClipContent = true
				} else {
					report.add(id.String(), "clip", "unsupported clipping geometry")
				}
			}
			if n.Locked || n.IsMask || n.HasSymbol || n.ComponentSet {
				report.add(id.String(), "nodeSemantics", "lock/mask/component semantics not mapped")
			}
			layoutNode := n
			if isDefinition {
				layoutNode.Kind = "FRAME"
			}
			layout, layoutErr := nativeStack(layoutNode)
			if layoutErr == nil && n.Stack.Direction == "GRID" {
				var g codec.GridLayout
				var children map[codec.ID]codec.GridItemRecord
				g, children, layoutErr = source.GridRecords(ctx, id)
				if layoutErr == nil {
					layout.Grid = nativeGrid(g)
					for k, v := range children {
						gridChildren[k] = v
					}
				}
			}
			if layoutErr == nil && !n.LayoutAbsolute {
				if item, ok := gridChildren[id]; ok {
					layoutErr = applyGridItem(&layout, item)
				}
			}
			if layoutErr == nil {
				layoutErr = target.SetNativeLayout(layout)
			}
			if layoutErr != nil {
				report.add(id.String(), "layout", layoutErr.Error())
			}
			if kind == "VECTOR" {
				used, e := importNativeVector(ctx, source, n, &target)
				if e != nil {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					if errors.Is(e, kiwi.ErrLimit) || errors.Is(e, io.ErrUnexpectedEOF) {
						return e
					}
					report.add(id.String(), "vector", e.Error())
					delete(report.IDMapping, id.String())
					return nil
				}
				for _, index := range used {
					usedBlobs[index] = true
				}
			}
			if kind == "TEXT" {
				target.Text, target.Font, target.FontStyle, target.FontSize = n.Text, n.FontFamily, n.FontStyle, n.FontSize
				if n.FontPostScript != "" {
					report.add(id.String(), "fontName.postscript", "specific face mapping not preserved")
				}
				if target.Font == "" || target.FontStyle == "" || target.FontSize <= 0 {
					report.add(id.String(), "font", "invalid or missing source font")
					target.Font = "Noto Sans SC"
					target.FontStyle = "Regular"
					target.FontSize = 16
				}
			}
			fills, e := source.Fills(ctx, id)
			if e != nil {
				return e
			}
			if _, ok := bindings["fill"]; ok {
				if len(fills) != 1 {
					return errors.New("missing validated bound fill")
				}
				p := &fills[0]
				p.Color.A *= p.Opacity
				p.Opacity = 1
				p.Bound = false
				p.ColorBinding = nil
			}
			strokes, e := source.Strokes(ctx, id)
			if e != nil {
				return e
			}
			if kind == "FRAME" || kind == "RECTANGLE" || kind == "ELLIPSE" || kind == "VECTOR" {
				bitmap := len(fills) == 1 && fills[0].Kind == "IMAGE"
				if !bitmap {
					if e := importNativePaints(ctx, source, n, &target, fills, strokes); e != nil {
						if ctx.Err() != nil {
							return ctx.Err()
						}
						if errors.Is(e, kiwi.ErrLimit) || errors.Is(e, io.ErrUnexpectedEOF) {
							return e
						}
						report.add(id.String(), "paints", e.Error())
						// In explicitly lossy mode keep a valid unpainted
						// vector/shape rather than an invalid declaration.
						target.Fill = nil
					}
					goto appearanceDone
				}
			}
			if len(strokes) > 0 {
				report.add(id.String(), "strokes", "strokes not mapped")
			}
			if len(fills) > 1 {
				report.add(id.String(), "fills", "multiple fills not mapped")
			}
			if len(fills) == 1 {
				p := fills[0]
				if !p.Visible || p.Bound || p.ColorBinding != nil || p.OtherBinding || p.Gradient != nil || p.BlendMode != "NORMAL" && p.BlendMode != "" {
					report.add(id.String(), "fill", "complex fill not mapped")
				}
				if p.Visible && p.Kind == "SOLID" {
					target.Fill = &design.Color{R: p.Color.R, G: p.Color.G, B: p.Color.B, A: p.Color.A * p.Opacity}
				} else if p.Visible && p.Kind == "IMAGE" && kind == "RECTANGLE" && p.ImageRotation == 0 && p.ImageScale == 0 && p.Opacity == 1 && !p.ImageColorManaged && p.ImageAdjustments == (codec.ImageAdjustments{}) {
					mode, crop, ok := nativeBitmapPlacement(p)
					if !ok {
						report.add(id.String(), "fill", "unsupported image sampling")
						goto appearanceDone
					}
					appearance.ImageMode, appearance.Crop = mode, crop
					data, e := source.Image(ctx, p.ImageHash)
					if e != nil {
						return e
					}
					h := sha256.Sum256(data)
					target.Image = hex.EncodeToString(h[:])
					assets[target.Image] = data
					usedImages["images/"+p.ImageHash] = true
					if appearance.Radius != 0 {
						report.add(id.String(), "cornerRadius", "rounded image not mapped")
						appearance.Radius = 0
					}
				} else {
					report.add(id.String(), "fill", "unsupported fill or sampling")
				}
			}
		appearanceDone:
			if kind == "TEXT" {
				typography, e := importTypography(ctx, source, n, target, fills, strokes)
				if e == nil {
					e = target.SetTypography(typography)
				}
				if e != nil {
					report.add(id.String(), "typography", e.Error())
				}
			}
			if e := target.SetAppearance(appearance); e != nil {
				report.add(id.String(), "appearance", e.Error())
			}
		} else if !n.Visible || n.Opacity != 1 || n.Radius != 0 || n.ClipsContent {
			report.add(id.String(), "appearance", "page appearance not mapped")
		}
		if len(bindings) > 0 {
			if e := target.SetBindings(bindings); e != nil {
				return e
			}
		}
		if isDefinition {
			if e := target.SetComponent(design.Component{Definition: true}); e != nil {
				return e
			}
		}
		nodes = append(nodes, target)
		for i, child := range n.Children {
			if kind != "PAGE" && kind != "FRAME" && kind != "GROUP" {
				report.add(child.String(), "parent", "unsupported shape child")
				continue
			}
			if e := walk(child, key, int64(i)); e != nil {
				return e
			}
		}
		return nil
	}
	for i, id := range source.Pages() {
		if e = walk(id, "", int64(i)); e != nil {
			return nil, report, e
		}
	}
	if len(usedBlobs) != inv.Blobs {
		report.add("", "blobs", "unreferenced or unsupported source blobs not retained")
	}
	resourceCount := 0
	if variableImport != nil {
		resourceCount = len(variableImport.resources)
	}
	if len(report.IDMapping)+resourceCount+1 != inv.Nodes {
		report.add("", "nodeCoverage", "source records not represented in the native tree")
	}
	for _, name := range inv.ArchiveMembers {
		if strings.HasPrefix(name, "images/") && !usedImages[name] {
			report.add("", "archive."+name, "unreferenced or unsupported image not retained")
		}
	}
	if len(report.Losses) > 0 && !allowLoss {
		return nil, report, ErrLoss
	}
	result, e := design.FromRecords(ctx, identity(sourceSHA256), nodes, assets)
	if e != nil {
		return nil, report, e
	}
	// A portable layout import may not silently reinterpret stale cached
	// geometry or unrepresented sizing. Check every derived rectangle.
	view, e := result.ResolveNative(ctx)
	if e != nil {
		return nil, report, e
	}
	for _, n := range nodes {
		effective, ok := view.Node(n.ID)
		if !ok {
			return nil, report, errors.New("missing imported layout node")
		}
		difference := func(a, b float32) bool { return a-b > 0.01 || b-a > 0.01 }
		width, height := n.Width, n.Height
		if bounds, ok := savedInstanceBounds[n.ID]; ok {
			width, height = bounds[0], bounds[1]
		}
		if difference(n.X, effective.X) || difference(n.Y, effective.Y) || difference(width, effective.Width) || difference(height, effective.Height) {
			report.add(n.ID, "layout.geometry", "stored FIG layout differs from portable evaluation")
		}
	}
	hasComponents := len(savedInstanceBounds) > 0
	for _, n := range nodes {
		hasComponents = hasComponents || n.Extensions[design.ComponentExtension] != nil
	}
	if variableImport != nil {
		plan, e := planLiteralVariables(ctx, result, view)
		if e != nil {
			return nil, report, e
		}
		if plan == nil {
			report.add("", "variables", "unmapped authored fallback or variable scope")
		}
	}
	if hasComponents {
		plan, e := planLiteralComponents(ctx, result, view)
		if e != nil {
			return nil, report, e
		}
		if plan == nil {
			report.add("", "components", "component scope exceeds the independently editable fixed literal subset")
		}
	}
	if report.LossCount > 0 && !allowLoss {
		return nil, report, ErrLoss
	}
	return result, report, nil
}

// ResolveNativeID returns the full projection mapping, even when the public report is bounded.
func (r Report) ResolveNativeID(id string) (string, bool) {
	if r.resolved != nil {
		v, ok := r.resolved[id]
		return v, ok
	}
	v, ok := r.IDMapping[id]
	return v, ok
}
