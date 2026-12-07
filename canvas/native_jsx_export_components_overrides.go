package canvas

import (
	"maps"
	"slices"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
)

const nativeJSXUnsupportedOverrides = "Some descendant overrides cannot be reapplied by the JSX importer. Export the descendant by its instance path for its effective appearance."

func (e *nativeJSXExport) instanceOverrides(geometry figcodec.InstanceGeometry) error {
	if len(geometry.Overrides) == 0 {
		return nil
	}
	ctx, doc := e.session.ctx, e.session.doc
	resolved, err := doc.ResolveInstanceEdits(ctx, geometry)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		e.warn(nativeJSXUnsupportedOverrides)
		return nil
	}
	edits := maps.Clone(resolved.Overrides)
	delete(edits, resolved.Definition.String())
	if len(edits) == 0 {
		return nil
	}
	type target struct {
		name string
		data map[string]any
	}
	var candidates []target
	names := make(map[string]int)
	owner := geometry.Owner.String()
	var parent figcodec.Node
	var protected bool
	err = e.session.walkNativeOccurrences(geometry.Owner, e.styles, func(layer figcodec.InstanceOccurrence, scope nativeOccurrenceScope, children func() error) error {
		oldParent, oldProtected := parent, protected
		parent = layer.Layer
		protected = protected || parent.Locked || parent.IsMask
		defer func() { parent, protected = oldParent, oldProtected }()
		relative, descendant := strings.CutPrefix(layer.Path, owner+"/")
		if !descendant {
			return children()
		}
		edit, hasEdit := edits[relative]
		name := layer.Layer.Name
		source, _ := doc.Node(layer.Layer.ID)
		if hasEdit && edit.Name != nil {
			// 导入时布局仍使用重命名前的源图层名。
			name = source.Name
		}
		names[name]++
		if hasEdit {
			delete(edits, relative)
			placed := &nativeJSXOccurrence{layer: layer, scope: scope}
			if protected {
				e.warn(nativeJSXUnsupportedOverrides)
				return children()
			}
			data, missing := e.namedOverrideValues(placed, source, oldParent, edit, resolved.Scale)
			if missing {
				e.warn(nativeJSXUnsupportedOverrides)
			}
			if len(data) != 0 {
				candidates = append(candidates, target{name, data})
			}
		}
		return children()
	})
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		e.warn(nativeJSXUnsupportedOverrides)
		return nil
	}
	overrides := make(map[string]any)
	for _, candidate := range candidates {
		if candidate.name == "" || names[candidate.name] != 1 {
			e.warn("Overrides on unnamed or ambiguously named instance layers cannot be reapplied by JSX.")
			continue
		}
		for field, value := range candidate.data {
			overrides[candidate.name+":"+field] = value
		}
	}
	if len(edits) != 0 || len(resolved.UnmatchedHistoricalOverrides) != 0 {
		e.warn(nativeJSXUnsupportedOverrides)
	}
	if len(overrides) != 0 {
		e.out.literalAttr("overrides", overrides)
	}
	return e.out.err
}

func (e *nativeJSXExport) namedOverrideValues(placed *nativeJSXOccurrence, source, parent figcodec.Node, edit figcodec.InstanceEdit, scale float32) (map[string]any, bool) {
	layer := placed.layer
	out := make(map[string]any)
	if source.Locked || source.IsMask || source.Internal || layer.Layer.Locked {
		return out, true
	}
	if edit.Name != nil {
		out["name"] = layer.Layer.Name
	}
	reflowNeeded := parent.IsFittedGroup() || parent.Stack.Direction != "" && parent.Stack.Direction != "NONE" && !source.LayoutAbsolute
	missing := nativeJSXOtherOverrideFields(edit)
	if edit.Visible != nil {
		if reflowNeeded && source.Visible != layer.Layer.Visible {
			missing = true
		} else {
			out["visible"] = layer.Layer.Visible
		}
	}
	if edit.Opacity != nil {
		out["opacity"] = layer.Layer.Opacity
	}
	if edit.FillPaints != nil || edit.FillStyle != nil {
		if fill, ok := e.namedOverrideFill(placed); ok {
			out["fills"] = []any{fill}
		} else {
			missing = true
		}
	}
	if edit.TextData != nil {
		if !figcodec.RequiresPlacedTextDrawing(edit.TextData) {
			out["text"] = layer.OccurrenceCharacters()
		} else {
			missing = true
		}
	}
	for field, value := range edit.Typography {
		switch field {
		case "fontSize":
			if size, ok := value.(float32); ok {
				out["fontSize"] = size * scale
			} else {
				missing = true
			}
		case "fontName":
			family, name, err := figcodec.OccurrenceFontName(value)
			_, sourceItalic := figcodec.RecordedFontFace(source.FontFamily, source.FontStyle, nil)
			weight, italic := figcodec.RecordedFontFace(family, name, nil)
			if err == nil && family == source.FontFamily && italic == sourceItalic {
				out["fontWeight"] = weight
			} else {
				missing = true
			}
		case "fontVersion", "textExplicitLayoutVersion", "textUserLayoutVersion", "textBidiVersion":
			// 导入会重新生成排版，版本不属于可编辑覆盖。
		default:
			missing = true
		}
	}
	if source.Kind != "TEXT" {
		return out, missing
	}
	if reflowNeeded && (source.TextFormat.AutoResize == "HEIGHT" || source.TextFormat.AutoResize == "WIDTH_AND_HEIGHT") {
		for _, field := range [...]string{"text", "fontSize", "fontWeight"} {
			if _, ok := out[field]; ok {
				delete(out, field)
				missing = true
			}
		}
	}
	return out, missing
}

func (e *nativeJSXExport) namedOverrideFill(placed *nativeJSXOccurrence) (map[string]any, bool) {
	node := placed.layer.Layer
	if !slices.Contains([]string{"RECTANGLE", "ROUNDED_RECTANGLE", "ELLIPSE", "STAR", "REGULAR_POLYGON", "FRAME"}, node.Kind) {
		return nil, false
	}
	paints, err := e.resolvedPaints(node.ID, false, placed)
	if err != nil || len(paints) != 1 {
		return nil, false
	}
	paint := paints[0]
	if paint.Kind != "SOLID" || !paint.Visible || !nativeJSXNormalBlend(paint.BlendMode) {
		return nil, false
	}
	value, err := nativeJSXFill(paint)
	return value, err == nil
}

func nativeJSXOtherOverrideFields(edit figcodec.InstanceEdit) bool {
	return edit.Size != nil || edit.Transform != nil || edit.Locked != nil || edit.ClipsContent != nil ||
		edit.HasCornerOverride() || edit.HasStrokeOverride() || edit.Replacement != nil ||
		edit.StrokePaints != nil || edit.StrokeStyle != nil || edit.Effects != nil || edit.EffectStyle != nil ||
		len(edit.ComponentAssignments) != 0 || len(edit.VariableModes) != 0 || len(edit.Presentation) != 0 ||
		edit.FillGeometry != nil || edit.StrokeGeometry != nil || edit.VectorNetwork != nil ||
		edit.Hyperlink != nil || len(edit.FontFeatures) != 0 || len(edit.StackDistances) != 0 ||
		edit.StackPrimarySizing != "" || edit.StackCounterSizing != "" || edit.StackPositioning != "" ||
		edit.StackPrimaryAlign != "" || edit.StackCounterAlign != "" || edit.StackChildAlign != ""
}
