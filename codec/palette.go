package codec

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"math"
	"slices"

	"github.com/godeps/gofig/codec/kiwi"
)

const (
	paletteLimit = 20_000

	paletteInternal     = "shared-style-or-internal-definition"
	paletteComponent    = "component-definition"
	paletteNestedPaints = "nested-text-or-vector-paints"
	paletteInstance     = "unsupported-instance-override"
	paletteBinding      = "unsupported-paint-binding"
)

var (
	errPaletteLimit    = errors.New("The palette subtree exceeds 20,000 layers.")
	errPaletteBinding  = errors.New("无法解析纯色绑定")
	errPaletteOverride = errors.New("无法确定实例覆盖的原始颜料")
)

// PaletteLayer 是调色板遍历中一个真实图层或实例放置。跳过的图层只提供标识和原因。
type PaletteLayer struct {
	ID, Name, SkipReason string
	owner                ID
	path                 []ID
	lists                [2]palettePaintList
}

type palettePaintList struct {
	field  *kiwi.Field
	raw    []byte
	solids []paletteSolid
}

type paletteSolid struct {
	index   int
	color   Color
	opacity float32
	detach  bool
}

var paletteFields = [...]paintFields{fillFields, strokeFields}

// SolidColors 按原始颜料顺序返回有效的纯色填充或描边。
func (l PaletteLayer) SolidColors(stroke bool) iter.Seq[Color] {
	index := 0
	if stroke {
		index = 1
	}
	return func(yield func(Color) bool) {
		for _, solid := range l.lists[index].solids {
			if !yield(solid.color) {
				return
			}
		}
	}
}

// PaletteRGBKey 以双精度计算每个通道的 8 位舍入值，与编辑器使用的颜色匹配规则相同。
func PaletteRGBKey(color Color) [3]byte {
	var rgb [3]byte
	for i, channel := range [...]float32{color.R, color.G, color.B} {
		rgb[i] = byte(math.Round(min(max(0, float64(channel)), 1) * 255))
	}
	return rgb
}

type paletteReader struct {
	styles    *StyleResolver
	layers    []PaletteLayer
	instances map[ID]*paletteInstanceRecord
	visited   int
}

// ReadPalette 遍历真实子树或指定放置内的子树，在当前文档中解析样式、模式和实例覆盖。
func (r *StyleResolver) ReadPalette(ctx context.Context, root ID, occurrence string) ([]PaletteLayer, error) {
	doc := r.document
	node, found := doc.Node(root)
	if !found {
		return nil, errors.New("The palette root does not exist.")
	}
	reader := paletteReader{styles: r, instances: make(map[ID]*paletteInstanceRecord)}
	var inherited string
	for parent := node; parent.HasParent; {
		parent, found = doc.Node(parent.Parent)
		if !found {
			break
		}
		var err error
		inherited, err = reader.protection(ctx, parent, inherited)
		if err != nil {
			return nil, err
		}
	}
	if occurrence != "" && (node.Kind != "INSTANCE" || inherited != "") {
		return nil, errors.New("The palette root must be a resolvable instance layer.")
	}
	if err := reader.layer(ctx, node, inherited, occurrence); err != nil {
		return nil, err
	}
	return reader.layers, nil
}

func (r *paletteReader) visit(ctx context.Context) error {
	r.visited++
	if r.visited > paletteLimit {
		return errPaletteLimit
	}
	return ctx.Err()
}

func (r *paletteReader) protection(ctx context.Context, node Node, inherited string) (string, error) {
	if node.Internal || inherited == paletteInternal {
		return paletteInternal, nil
	}
	d := r.styles.document
	raw, err := lookupField(ctx, d.node, d.records[d.nodeRef(node.ID).recordIndex], "styleType")
	if err != nil {
		return "", err
	}
	if raw != nil {
		kind, err := readEnum(ctx, d.node.Field("styleType"), raw)
		if err != nil {
			return "", err
		}
		switch kind {
		case "FILL", "TEXT", "EFFECT", "GRID":
			return paletteInternal, nil
		}
	}
	if node.Kind == "SYMBOL" || node.Kind == "COMPONENT_SET" || node.ComponentSet {
		return paletteComponent, nil
	}
	return inherited, nil
}

func (r *paletteReader) layer(ctx context.Context, node Node, inherited, occurrence string) error {
	reason, err := r.protection(ctx, node, inherited)
	if err != nil {
		return err
	}
	if node.Kind == "INSTANCE" && reason == "" {
		return r.instance(ctx, node, occurrence)
	}
	if occurrence != "" {
		return errors.New("The palette root must be a resolvable instance layer.")
	}
	if err := r.visit(ctx); err != nil {
		return err
	}
	entry := PaletteLayer{ID: node.ID.String(), Name: node.Name, SkipReason: reason, owner: node.ID}
	if reason == "" {
		if err := r.readLayer(ctx, &entry, node, nil, nil); err != nil {
			return err
		}
	}
	r.layers = append(r.layers, entry)
	// 内部定义和组件定义的后代同样占用遍历预算。局部颜料限制只作用于当前层。
	for _, id := range slices.Backward(r.styles.document.SceneSourceChildren(node)) {
		child, _ := r.styles.document.Node(id)
		if err := r.layer(ctx, child, reason, ""); err != nil {
			return err
		}
	}
	return nil
}

func (r *paletteReader) readLayer(
	ctx context.Context,
	entry *PaletteLayer,
	node Node,
	occurrence *InstanceOccurrence,
	scope func() (*VariableScope, error),
) error {
	nested, err := r.nestedPaints(ctx, node, occurrence)
	if err != nil {
		return err
	}
	if nested {
		entry.SkipReason = paletteNestedPaints
		return nil
	}
	if scope == nil {
		scope = func() (*VariableScope, error) {
			variables, err := r.styles.Variables(ctx, nil)
			if err != nil {
				return nil, err
			}
			return variables.Scope(ctx, node.ID)
		}
	}
	for i, fields := range paletteFields {
		var list palettePaintList
		if occurrence == nil {
			list, err = r.layerList(ctx, node.ID, fields, true)
		} else {
			list, err = r.occurrenceList(ctx, *occurrence, fields)
		}
		if err == nil {
			err = list.resolve(ctx, scope)
		}
		switch {
		case errors.Is(err, errPaletteBinding):
			entry.SkipReason = paletteBinding
		case errors.Is(err, errPaletteOverride):
			entry.SkipReason = paletteInstance
		case err != nil:
			return err
		default:
			entry.lists[i] = list
			continue
		}
		entry.lists = [2]palettePaintList{}
		break
	}
	return nil
}

func (r *paletteReader) layerList(ctx context.Context, id ID, fields paintFields, styled bool) (palettePaintList, error) {
	key := fields.value
	if styled {
		var err error
		id, key, err = r.styles.paintSource(ctx, id, fields)
		if err != nil {
			return palettePaintList{}, err
		}
	}
	d := r.styles.document
	node := d.nodeRef(id)
	if node == nil {
		return palettePaintList{}, fmt.Errorf("FIG 颜料来源 %s 不存在", id)
	}
	raw, err := lookupField(ctx, d.node, d.records[node.recordIndex], key)
	return palettePaintList{field: d.node.Field(key), raw: raw}, err
}

func (list *palettePaintList) resolve(ctx context.Context, scope func() (*VariableScope, error)) error {
	if list.raw == nil {
		return nil
	}
	var index int
	return list.field.VisitRecords(ctx, list.raw, func(def *kiwi.Definition, raw []byte) error {
		position := index
		index++
		kind, err := lookupField(ctx, def, raw, "type")
		if err != nil || kind == nil {
			return err
		}
		name, err := readPaintEnum(ctx, def.Field("type"), kind)
		if err != nil || name != "SOLID" {
			return err
		}
		paint, err := readPaint(ctx, def, raw)
		if err != nil {
			return err
		}
		detach := paint.Bound
		if paint.OtherBinding && paint.ColorBinding == nil {
			// 仅有透明度绑定不影响 RGB 匹配，写回时保留它的原始字段。
			var opacityOnly bool
			err := def.Visit(ctx, raw, func(field *kiwi.Field, _ []byte) error {
				switch field.Name {
				case "colorVar", "imageVar", "componentPropAssignments", "stopsVar":
					return errPaletteBinding
				case "opacityVar":
					opacityOnly = true
				}
				return nil
			})
			if err != nil {
				return err
			}
			detach = !opacityOnly
		}
		if detach {
			variables, err := scope()
			if err != nil {
				return err
			}
			paint, _, err = variables.ResolvePaintColor(paint)
			if err != nil {
				return errPaletteBinding
			}
		}
		list.solids = append(list.solids, paletteSolid{
			index: position, color: paint.Color, opacity: paint.Opacity, detach: detach,
		})
		return nil
	})
}

func (r *paletteReader) nestedPaints(ctx context.Context, node Node, occurrence *InstanceOccurrence) (bool, error) {
	d := r.styles.document
	if node.Kind == "TEXT" || node.Kind == "TEXT_PATH" || node.Kind == "VECTOR" && node.Text != "" {
		data, derived, err := d.TextData(ctx, node.ID)
		if err != nil {
			return false, err
		}
		if occurrence != nil {
			for _, edit := range occurrence.Edits {
				if edit.TextData != nil {
					data = edit.TextData
				}
				if edit.TextMetrics != nil {
					derived = edit.TextMetrics
				}
			}
			if occurrence.PropertyTextData != nil {
				data = occurrence.PropertyTextData
			}
		}
		if paletteTextPaints(data) || paletteTextPaints(derived) {
			return true, nil
		}
	}
	if node.Kind != "VECTOR" && node.Kind != "TEXT_PATH" {
		return false, nil
	}
	network, err := d.VectorNetwork(ctx, node.ID)
	if err != nil {
		return false, err
	}
	if paletteVectorPaints(network, nil) {
		return true, nil
	}
	if network != nil && len(network.styles) != 0 {
		paths, _, err := d.savedGeometry(ctx, node.ID, false, false)
		if err != nil {
			return false, err
		}
		if paletteVectorPaints(network, paths) {
			return true, nil
		}
	}
	if occurrence != nil {
		for _, edit := range occurrence.Edits {
			if paletteVectorPaints(edit.VectorNetwork, edit.FillGeometry) {
				return true, nil
			}
		}
	}
	return false, nil
}

func paletteTextPaints(data map[string]any) bool {
	ids, _ := data["characterStyleIDs"].([]any)
	if len(ids) == 0 {
		return false
	}
	table := TextStyleTable(data)
	for _, value := range ids {
		id, _ := value.(uint32)
		row := table[id]
		paints, _ := row["fillPaints"].([]any)
		ref, _ := row["styleIdForFill"].(map[string]any)
		if len(paints) != 0 || activeVectorStyleReference(ref) {
			return true
		}
	}
	return false
}

func paletteVectorPaints(network *VectorNetwork, paths []GeometryPath) bool {
	if network == nil {
		return false
	}
	if network.HasActiveStrokeStyles() || slices.ContainsFunc(network.Regions, func(region VectorRegion) bool {
		return len(region.Paints) != 0 || activeVectorStyleReference(region.FillStyle)
	}) {
		return true
	}
	// 路径轮廓可以通过 styleID 引用未直接挂在区域上的表项。
	for _, path := range paths {
		style := network.styles[path.Style]
		if len(style.fills) != 0 || activeVectorStyleReference(style.fillStyle) ||
			activeVectorStyleReference(style.vertex.StrokeStyle) {
			return true
		}
	}
	return false
}
