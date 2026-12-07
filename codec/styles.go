package codec

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/godeps/gofig/codec/kiwi"
)

// ErrDuplicateStyleAsset 表示同一资产键和版本指向多个样式定义。
var ErrDuplicateStyleAsset = errors.New("样式资源标识重复")

// SharedStyle 保存样式定义和源字段。Fields 由解析器持有，调用方只读。
type SharedStyle struct {
	Kind   string
	Node   Node
	Fields map[string]any
	Linked bool
}

// StyleResolver 在一次转换、预览或编辑期间复用本地共享样式及资产索引。
type StyleResolver struct {
	document  *Document
	styles    map[ID]SharedStyle
	assets    map[string]map[string]ID
	fallback  map[string]ID
	variables *VariableResolver
}

// NewStyleResolver 为指定文档创建共享样式解析器。修改样式定义后应重新创建。
func NewStyleResolver(document *Document) *StyleResolver {
	return &StyleResolver{document: document, styles: make(map[ID]SharedStyle)}
}

// Variables 延迟建立与样式共用的变量解析器。调用方可传入已读取的索引。
func (r *StyleResolver) Variables(ctx context.Context, index *VariableIndex) (*VariableResolver, error) {
	if r.variables != nil {
		return r.variables, nil
	}
	if index == nil {
		resources, err := r.document.VariableResources(ctx)
		if err != nil {
			return nil, err
		}
		index, err = IndexVariables(resources)
		if err != nil {
			return nil, err
		}
	}
	r.variables = NewVariableResolver(r.document, index)
	return r.variables, nil
}

// Reference 解析样式引用。found 表示可读取本地定义，exact 表示引用具有确定的源 ID。
func (r *StyleResolver) Reference(ctx context.Context, ref map[string]any) (id ID, found, exact bool, err error) {
	if value := ref["guid"]; value != nil {
		id, found = styleGUID(value)
		return id, found, found, nil
	}
	asset, _ := ref["assetRef"].(map[string]any)
	key, _ := asset["key"].(string)
	version, _ := asset["version"].(string)
	if key == "" {
		return ID{}, false, false, nil
	}
	if r.assets == nil {
		if err := r.indexAssets(ctx); err != nil {
			return ID{}, false, false, err
		}
	}
	versions := r.assets[key]
	if id, found := versions[version]; found {
		return id, true, true, nil
	}
	id, found = r.fallback[key]
	return id, found, version == "" && len(versions) == 1, nil
}

func (r *StyleResolver) indexAssets(ctx context.Context) error {
	assets := make(map[string]map[string]ID)
	fallback := make(map[string]ID)
	for _, id := range r.document.order {
		var key, version string
		if err := r.document.VisitFields(ctx, id, func(field *kiwi.Field, raw []byte) error {
			var target *string
			switch field.Name {
			case "key":
				target = &key
			case "version":
				target = &version
			default:
				return nil
			}
			value, err := readScalar[string](ctx, field, raw)
			*target = value
			return err
		}); err != nil {
			return err
		}
		if key == "" {
			continue
		}
		versions := assets[key]
		if versions == nil {
			versions = make(map[string]ID)
			assets[key] = versions
		}
		if prior, found := versions[version]; found && prior != id {
			return fmt.Errorf("%w: %q 的版本 %q", ErrDuplicateStyleAsset, key, version)
		}
		versions[version], fallback[key] = id, id
	}
	r.assets, r.fallback = assets, fallback
	return nil
}

// Read 读取指定共享样式。不存在的定义返回空样式，保留图层已有的本地外观。
func (r *StyleResolver) Read(ctx context.Context, id ID) (SharedStyle, error) {
	if style, exists := r.styles[id]; exists {
		return style, nil
	}
	var style SharedStyle
	if node, found := r.document.Node(id); found {
		style.Node = node
		err := r.document.VisitFields(ctx, id, func(field *kiwi.Field, raw []byte) error {
			switch field.Name {
			case "styleIdForFill", "styleIdForStrokeFill", "styleIdForText", "styleIdForEffect", "styleIdForGrid":
				value, err := field.DecodeValue(ctx, raw, 1024)
				if err != nil {
					return err
				}
				ref, _ := value.(map[string]any)
				_, hasID := styleGUID(ref["guid"])
				style.Linked = style.Linked || hasID || ref["assetRef"] != nil
				return nil
			case "styleType", "fontName", "fontSize", "lineHeight", "letterSpacing", "textCase", "fillPaints", "effects", "layoutGrids",
				"textDecoration", "textDecorationStyle", "textDecorationSkipInk", "textDecorationThickness", "textUnderlineOffset",
				"textDecorationFillPaints", "fontVariations", "detachOpticalSizeFromFontSize", "semanticWeight", "semanticItalic":
			default:
				if !IsFontFeatureField(field.Name) {
					return nil
				}
			}
			value, err := field.DecodeValue(ctx, raw, 65_536)
			if err != nil {
				return err
			}
			if style.Fields == nil {
				style.Fields = make(map[string]any)
			}
			style.Fields[field.Name] = value
			return nil
		})
		if err != nil {
			return SharedStyle{}, err
		}
		style.Kind, _ = style.Fields["styleType"].(string)
	}
	r.styles[id] = style
	return style, nil
}

func styleGUID(value any) (ID, bool) {
	fields, _ := value.(map[string]any)
	session, hasSession := fields["sessionID"].(uint32)
	local, hasLocal := fields["localID"].(uint32)
	id := ID{Session: session, Local: local}
	return id, hasSession && hasLocal && id != (ID{Session: math.MaxUint32, Local: math.MaxUint32})
}

// ApplyText 用定义中的共享属性覆盖文字视图，保留内容、图层位置和本地排版设置。
func (s SharedStyle) ApplyText(node Node) Node {
	if s.Kind != "TEXT" || s.Node.Kind != "TEXT" {
		return node
	}
	if _, ok := s.Fields["fontName"]; ok {
		node.FontFamily, node.FontStyle, node.FontPostScript = s.Node.FontFamily, s.Node.FontStyle, s.Node.FontPostScript
	}
	if _, ok := s.Fields["fontVariations"]; ok {
		node.HasFontAxes, node.FontAxes = s.Node.HasFontAxes, s.Node.FontAxes
	}
	if _, ok := s.Fields["detachOpticalSizeFromFontSize"]; ok {
		node.DetachedOpticalSize = s.Node.DetachedOpticalSize
	}
	if _, ok := s.Fields["fontSize"]; ok {
		node.FontSize = s.Node.FontSize
	}
	if _, ok := s.Fields["lineHeight"]; ok {
		node.LineHeight = s.Node.LineHeight
	}
	if _, ok := s.Fields["letterSpacing"]; ok {
		node.LetterSpacing = s.Node.LetterSpacing
	}
	if _, ok := s.Fields["textCase"]; ok {
		node.TextFormat.Case = s.Node.TextFormat.Case
	}
	node.TextFormat.Appearance.applyFields(s.Fields)
	node.TextFormat.Decoration = s.Node.TextFormat.Decoration
	return node
}

// TextStyle 返回图层的有效共享文字样式。缺失引用时保留原有文字属性。
func (r *StyleResolver) TextStyle(ctx context.Context, id ID) (SharedStyle, error) {
	return r.layerStyle(ctx, id, "styleIdForText", "TEXT")
}

// OccurrenceTextStyle 解析路径声明的文字样式链接。
func (r *StyleResolver) OccurrenceTextStyle(ctx context.Context, ref map[string]any) (SharedStyle, error) {
	return r.resolveStyle(ctx, ref, "TEXT")
}

func (r *StyleResolver) layerStyle(ctx context.Context, id ID, reference, kind string) (SharedStyle, error) {
	var ref map[string]any
	err := r.document.VisitFields(ctx, id, func(field *kiwi.Field, raw []byte) error {
		if field.Name != reference {
			return nil
		}
		value, err := field.DecodeValue(ctx, raw, 1024)
		ref, _ = value.(map[string]any)
		return err
	})
	if err != nil {
		return SharedStyle{}, err
	}
	return r.resolveStyle(ctx, ref, kind)
}

func (r *StyleResolver) resolveStyle(ctx context.Context, ref map[string]any, kind string) (SharedStyle, error) {
	target, found, _, err := r.Reference(ctx, ref)
	if err != nil || !found {
		return SharedStyle{}, err
	}
	style, err := r.Read(ctx, target)
	if err != nil || style.Kind != kind || kind == "TEXT" && style.Node.Kind != "TEXT" {
		return SharedStyle{}, err
	}
	if style.Linked {
		return SharedStyle{}, fmt.Errorf("样式 %s 引用另一套样式", target)
	}
	return style, nil
}

// TextNode 返回供原生预览和排版计算使用的有效文字图层。
func (r *StyleResolver) TextNode(ctx context.Context, node Node) (Node, error) {
	style, err := r.TextStyle(ctx, node.ID)
	return style.ApplyText(node), err
}

type paintFields struct{ value, reference string }

var (
	fillFields   = paintFields{"fillPaints", "styleIdForFill"}
	strokeFields = paintFields{"strokePaints", "styleIdForStrokeFill"}
)

func (r *StyleResolver) paintSource(ctx context.Context, id ID, fields paintFields) (ID, string, error) {
	style, err := r.layerStyle(ctx, id, fields.reference, "FILL")
	if _, ok := style.Fields["fillPaints"]; ok {
		return style.Node.ID, "fillPaints", err
	}
	return id, fields.value, err
}

// OccurrencePaints 返回实例图层在内外层覆盖合成后的颜料。调用方可以修改返回的切片。
func (r *StyleResolver) OccurrencePaints(ctx context.Context, layer InstanceOccurrence, stroke bool) ([]Paint, error) {
	source := layer.FillSource
	if stroke {
		source = layer.StrokeSource
	}
	for i := len(layer.Edits) - 1; i >= 0; i-- {
		edit := layer.Edits[i]
		paints, reference := edit.FillPaints, edit.FillStyle
		if stroke {
			paints, reference = edit.StrokePaints, edit.StrokeStyle
		}
		if reference != nil {
			style, err := r.resolveStyle(ctx, reference, "FILL")
			if err != nil {
				return nil, err
			}
			if _, found := style.Fields["fillPaints"]; found {
				return r.document.Fills(ctx, style.Node.ID)
			}
		}
		if paints != nil {
			return slices.Clone(paints), nil
		}
		if reference != nil {
			id, _ := styleGUID(reference["guid"])
			if id != (ID{Session: math.MaxUint32, Local: math.MaxUint32}) {
				return nil, fmt.Errorf("实例图层 %s 缺少共享颜料样式", layer.Path)
			}
			if stroke {
				return r.document.Strokes(ctx, source)
			}
			return r.document.Fills(ctx, source)
		}
	}
	return r.Paints(ctx, source, stroke)
}

// Paints 返回考虑共享样式后的填充或描边。变量仍相对于使用该样式的图层解析。
func (r *StyleResolver) Paints(ctx context.Context, id ID, stroke bool) ([]Paint, error) {
	fields := fillFields
	if stroke {
		fields = strokeFields
	}
	source, field, err := r.paintSource(ctx, id, fields)
	if err != nil {
		return nil, err
	}
	return r.document.paints(ctx, source, field)
}
