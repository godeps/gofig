package codec

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/godeps/gofig/codec/kiwi"
)

// FigJamSpec 描述一条 STICKY、SHAPE_WITH_TEXT 或 CONNECTOR 原生记录。
type FigJamSpec struct {
	Layer      LayerSpec
	Text       FigJamText
	Author     FigJamText
	AutoRename bool
	ShapeKind  string
	Truncate   bool
	Connector  *FigJamConnector
}

// FigJamText 描述生成子层的源文字和 UTF-16 样式。
type FigJamText struct {
	Layer      LayerSpec
	Runs       []InlineTextRun
	Paragraphs []InlineTextParagraph
}

// FigJamConnector 描述连接线的两个端点、线型与端帽。
type FigJamConnector struct {
	Start, End       FigJamEndpoint
	Line             string
	StartCap, EndCap string
}

// FigJamEndpoint 在父层坐标中保存自由端，或通过 GUID 与磁点绑定目标图层。
type FigJamEndpoint struct {
	Target   *ID
	Position VectorPoint
	Magnet   string
}

// AddFigJamLayer 写入可编辑的 FigJam 节点与其生成子层的源字段。
func (d *Document) AddFigJamLayer(ctx context.Context, spec FigJamSpec) (ID, error) {
	layer := spec.Layer
	parent := d.nodeRef(layer.Parent)
	if parent == nil || !layerContainer(parent.Kind) || d.parentDepth(parent.ID) >= 256 {
		return ID{}, errors.New("FigJam 节点要求可编辑的页面或容器")
	}
	if len(d.records) >= kiwi.MaxNodeRecords {
		return ID{}, kiwi.ErrLimit
	}
	if d.nextLocal == math.MaxUint32 {
		return ID{}, errors.New("FIG 图层 ID 空间耗尽")
	}
	if !validBounds(layer.Bounds) || !finite(layer.Radius) || layer.Radius < 0 ||
		layer.Solid != nil && !validColor(*layer.Solid) || layer.Opacity != nil && !unitInterval(*layer.Opacity) {
		return ID{}, errors.New("FigJam 节点的尺寸或外观无效")
	}
	if err := d.checkPlacedBooleanEdits(ctx, parent); err != nil {
		return ID{}, err
	}
	id := ID{Session: 1, Local: d.nextLocal + 1}
	visible := layer.Visual.Visible == nil || *layer.Visual.Visible
	fields := rootFields(Node{ID: id, Kind: layer.Kind, Name: layer.Name, Visible: visible})
	fields["parentIndex"] = encodeParent(parent.ID, nextPosition(d, parent))
	fields["autoRename"] = spec.AutoRename
	if layer.Opacity != nil {
		fields["opacity"] = *layer.Opacity
	}
	if err := createdVisual(layer, fields); err != nil {
		return ID{}, err
	}
	if err := createdLayout(layer.Layout, fields); err != nil {
		return ID{}, err
	}
	assets, err := d.createdPaints(ctx, layer, fields)
	if err != nil {
		return ID{}, err
	}
	overrides, err := d.figJamOverrides(ctx, &spec, fields)
	if err != nil {
		return ID{}, err
	}
	layer = spec.Layer
	if !validBounds(layer.Bounds) {
		return ID{}, errors.New("FigJam 连接线的包围盒无效")
	}
	fields["size"] = map[string]any{"x": layer.Bounds.Width, "y": layer.Bounds.Height}
	fields["transform"] = encodeMatrix(createdTransform(layer))
	// 保留生成模板的源数据。没有完整的字形和路由缓存时，由读取方重新排版。
	fields["nodeGenerationData"] = map[string]any{
		"overrides": overrides, "useFineGrainedSyncing": false, "diffOnlyRemovals": []any{},
	}
	if err := d.appendCreatedLayer(ctx, id, fields); err != nil {
		return ID{}, err
	}
	if len(assets) != 0 && d.assets == nil {
		d.assets = make(map[string][]byte)
	}
	for name, data := range assets {
		d.assets[name] = bytes.Clone(data)
	}
	parent = d.mutableNode(parent.ID)
	parent.Children = append(parent.Children, id)
	d.invalidateBooleansFrom(parent)
	return id, nil
}

func (d *Document) figJamOverrides(ctx context.Context, spec *FigJamSpec, fields map[string]any) ([]any, error) {
	label, err := d.figJamText(ctx, 1, spec.Text)
	if err != nil {
		return nil, err
	}
	background := figJamSlot(0)
	for _, name := range [...]string{"fillPaints", "strokePaints", "strokeWeight", "strokeAlign", "strokeCap", "strokeJoin", "dashPattern"} {
		if value, ok := fields[name]; ok {
			background[name] = value
			delete(fields, name)
		}
	}
	background["cornerRadius"] = spec.Layer.Radius
	overrides := []any{background, label}
	switch spec.Layer.Kind {
	case "STICKY":
		author, err := d.figJamText(ctx, 2, spec.Author)
		if err != nil {
			return nil, fmt.Errorf("FigJam 便签署名: %w", err)
		}
		overrides = append(overrides, author)
	case "SHAPE_WITH_TEXT":
		fields["shapeWithTextType"] = cmp.Or(spec.ShapeKind, "SQUARE")
		fields["shapeUserHeight"] = spec.Layer.Bounds.Height
		if spec.Truncate {
			fields["shapeTruncates"] = true
		}
		delete(label, "textAutoResize")
	case "CONNECTOR":
		if err := d.figJamConnector(spec, fields); err != nil {
			return nil, err
		}
		background["strokeCap"] = "ROUND"
		plate := figJamSlot(2)
		plate["visible"] = spec.Text.Layer.Text != ""
		plate["cornerRadius"] = float32(3)
		plate["fillPaints"] = []any{solidPaint(Color{R: 1, G: 1, B: 1, A: 1})}
		overrides = append(overrides, plate)
	default:
		return nil, fmt.Errorf("不支持创建 FigJam 节点类型 %q", spec.Layer.Kind)
	}
	return overrides, nil
}

// FigJam 模板用固定的虚拟会话和各模板内的槽号标识生成子层。
func figJamSlot(slot uint32) map[string]any {
	return map[string]any{"guidPath": map[string]any{"guids": []any{encodeID(ID{Session: 40_000_000, Local: slot})}}}
}

func (d *Document) figJamText(ctx context.Context, slot uint32, text FigJamText) (map[string]any, error) {
	spec := text.Layer
	spec.Kind = "TEXT"
	if err := validateLayerSpec(spec); err != nil {
		return nil, err
	}
	if len(spec.Text) > 1<<20 || !utf8.ValidString(spec.Text) || strings.ContainsRune(spec.Text, 0) {
		return nil, errors.New("FigJam 文字无效或过长")
	}
	fields := figJamSlot(slot)
	fields["visible"] = spec.Visual.Visible == nil || *spec.Visual.Visible
	if err := createdText(spec, fields); err != nil {
		return nil, err
	}
	assets, err := d.createdPaints(ctx, spec, fields)
	if err != nil {
		return nil, err
	}
	if len(assets) != 0 {
		return nil, errors.New("FigJam 文字填充暂不支持图片")
	}
	if len(text.Runs) == 0 && len(text.Paragraphs) == 0 {
		return fields, nil
	}
	// 复用普通文字的样式编码，只将编码后的文字数据写入生成槽。
	id := ID{Session: 1, Local: 1}
	scratch := Document{node: d.node, nodes: make(map[ID]*Node)}
	record := rootFields(Node{ID: id, Kind: "TEXT", Visible: true})
	maps.Copy(record, fields)
	if err := scratch.appendCreatedLayer(ctx, id, record); err != nil {
		return nil, err
	}
	if _, err := scratch.SetCreatedInlineText(ctx, id, text.Runs, text.Paragraphs); err != nil {
		return nil, err
	}
	source, _, err := scratch.TextData(ctx, id)
	if err != nil {
		return nil, err
	}
	fields["textData"] = source
	return fields, nil
}

func (d *Document) figJamConnector(spec *FigJamSpec, fields map[string]any) error {
	connector := spec.Connector
	if connector == nil {
		return errors.New("FigJam 连接线缺少端点配置")
	}
	line := cmp.Or(connector.Line, "ELBOWED")
	start, a, err := d.figJamEndpoint(spec.Layer.Parent, connector.Start, line)
	if err != nil {
		return fmt.Errorf("FigJam 连接线起点: %w", err)
	}
	end, b, err := d.figJamEndpoint(spec.Layer.Parent, connector.End, line)
	if err != nil {
		return fmt.Errorf("FigJam 连接线终点: %w", err)
	}
	fields["connectorStart"], fields["connectorEnd"] = start, end
	fields["connectorLineStyle"] = line
	fields["connectorStartCap"] = cmp.Or(connector.StartCap, "NONE")
	fields["connectorEndCap"] = cmp.Or(connector.EndCap, "ARROW_LINES")
	fields["connectorType"], fields["connectorVersion"] = "MANUAL", int32(1)
	spec.Layer.Bounds = Bounds{
		X: min(a[0], b[0]), Y: min(a[1], b[1]), Width: max(a[0], b[0]) - min(a[0], b[0]), Height: max(a[1], b[1]) - min(a[1], b[1]),
	}
	return nil
}

func (d *Document) figJamEndpoint(parent ID, end FigJamEndpoint, line string) (map[string]any, [2]float32, error) {
	guid := ID{Session: math.MaxUint32, Local: math.MaxUint32}
	position := [2]float32{float32(end.Position.X), float32(end.Position.Y)}
	anchor := position
	magnet := "NONE"
	if end.Target != nil {
		guid = *end.Target
		target, ok := d.Node(guid)
		if !ok || target.Kind == "CANVAS" || target.Kind == "DOCUMENT" || target.Kind == "CONNECTOR" || d.figJamPage(parent) != d.figJamPage(guid) {
			return nil, [2]float32{}, errors.New("端点要求同一页面的可连接图层")
		}
		magnet = cmp.Or(end.Magnet, "AUTO")
		if line == "STRAIGHT" {
			magnet = "CENTER"
		}
		x, y := target.Width/2, target.Height/2
		switch magnet {
		case "TOP":
			y = 0
		case "RIGHT":
			x = target.Width
		case "BOTTOM":
			y = target.Height
		case "LEFT":
			x = 0
		}
		inverse, ok := inverseTransform(d.worldTransform(parent))
		if !ok {
			return nil, [2]float32{}, errors.New("连接线父层的坐标变换不可逆")
		}
		m := multiplyTransform(inverse, d.worldTransform(guid))
		anchor = [2]float32{m[0]*x + m[1]*y + m[2], m[3]*x + m[4]*y + m[5]}
		position = [2]float32{}
	}
	if !finite(anchor[0]) || !finite(anchor[1]) {
		return nil, [2]float32{}, errors.New("连接线端点坐标无效")
	}
	return map[string]any{
		"endpointNodeID": encodeID(guid), "magnet": magnet, "position": map[string]any{"x": position[0], "y": position[1]},
	}, anchor, nil
}

func (d *Document) figJamPage(id ID) ID {
	for node := d.nodeRef(id); node != nil && node.HasParent; node = d.nodeRef(node.Parent) {
		if node.Kind == "CANVAS" {
			return node.ID
		}
	}
	return ID{}
}
