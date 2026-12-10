package codec

import (
	"bytes"
	"compress/flate"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"math"
	"sync"

	"github.com/godeps/gofig/codec/kiwi"
)

//go:generate bun ../scripts/generate-go-fig-schema.ts
//go:embed default-schema.bin
var defaultSchema []byte

// Bounds 描述父图层坐标系内的矩形。
type Bounds struct {
	X, Y, Width, Height float32
}

// Color 是各通道范围为 0 到 1 的 RGBA 色。
type Color struct {
	R, G, B, A float32
}

// LayerSpec 描述一个可编辑的新图层。
type LayerSpec struct {
	Parent           ID
	Kind             string
	BooleanOperation string
	Name             string
	Bounds           Bounds
	Solid            *Color
	Image            []byte
	Radius           float32
	Opacity          *float32
	Clips            bool
	Text             string
	FontFamily       string
	FontStyle        string
	FontSize         float32
	TextAutoResize   string
	// Visual、Layout、Typography 在创建时写入原生 FIG 属性。
	Visual     LayerVisual
	Layout     LayerLayout
	Typography LayerTypography
	Vector     *VectorNetwork
	bindings   *createdBindings
}

// The embedded compressed schema is immutable; parsed schema definitions
// remain per-document because Field pointers are exposed to visitors.
var defaultCompressedSchema = sync.OnceValues(func() ([]byte, error) { return deflateSchema(defaultSchema) })

// NewDocument 使用项目固定的 schema 创建包含一个可见页面的 FIG 文档。
func NewDocument(ctx context.Context, pageName string) (*Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	schema, err := kiwi.DecodeSchema(ctx, defaultSchema)
	if err != nil {
		return nil, err
	}
	message, err := schema.Message("Message")
	if err != nil {
		return nil, err
	}
	node, err := schema.Message("NodeChange")
	if err != nil {
		return nil, err
	}
	schemaDeflated, err := defaultCompressedSchema()
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	data, err := message.Build(ctx, map[string]any{
		"type": "NODE_CHANGES", "sessionID": uint32(0), "ackID": uint32(0),
		"nodeChanges": []any{}, "blobs": []any{},
	})
	if err != nil {
		return nil, err
	}
	document := &Document{
		canvas:  &Canvas{Kind: Design, Version: 101, Schema: defaultSchema, Data: data, schemaDeflated: schemaDeflated},
		message: message,
		node:    node,
		nodes:   make(map[ID]*Node),
		edited:  true,
	}
	identity := [6]float32{1, 0, 0, 0, 1, 0}
	root := Node{ID: ID{}, Name: "Document", Kind: "DOCUMENT", Visible: true, Opacity: 1, Transform: identity}
	if err := document.appendNode(ctx, &root, rootFields(root)); err != nil {
		return nil, err
	}
	page := Node{
		ID: ID{Local: 1}, Name: pageName, Kind: "CANVAS", HasParent: true, Visible: true,
		Parent: root.ID, Position: "!", Opacity: 1, Transform: identity,
	}
	fields := rootFields(page)
	fields["parentIndex"] = encodeParent(page.Parent, page.Position)
	if err := document.appendNode(ctx, &page, fields); err != nil {
		return nil, err
	}
	if err := document.linkHierarchy(ctx); err != nil {
		return nil, err
	}
	return document, nil
}

// AddLayer 添加独立的形状、容器或文字层。
func (d *Document) AddLayer(ctx context.Context, spec LayerSpec) (ID, error) {
	parent := d.mutableNode(spec.Parent)
	if parent == nil || !layerContainer(parent.Kind) {
		return ID{}, errors.New("新图层要求可编辑的页面或容器")
	}
	if d.parentDepth(parent.ID) >= 256 {
		return ID{}, errors.New("新图层嵌套超过 256 层")
	}
	if !validBounds(spec.Bounds) {
		return ID{}, errors.New("新图层坐标或尺寸无效")
	}
	if spec.Solid != nil && !validColor(*spec.Solid) {
		return ID{}, errors.New("新图层填充颜色无效")
	}
	if !finite(spec.Radius) || spec.Radius < 0 || spec.Opacity != nil &&
		(!finite(*spec.Opacity) || *spec.Opacity < 0 || *spec.Opacity > 1) {
		return ID{}, errors.New("新图层透明度或圆角无效")
	}
	if len(spec.Image) != 0 && (spec.Kind != "RECTANGLE" || spec.Solid != nil) {
		return ID{}, errors.New("新图像填充要求单独的矩形图层")
	}
	if len(d.records) >= kiwi.MaxNodeRecords {
		return ID{}, kiwi.ErrLimit
	}
	if err := validateLayerSpec(spec); err != nil {
		return ID{}, err
	}
	if err := d.checkPlacedBooleanEdits(ctx, parent); err != nil {
		return ID{}, err
	}
	id, err := d.createdGridLayerID(spec.Layout.Grid)
	if err != nil {
		return ID{}, err
	}
	layer := Node{ID: id, Name: spec.Name, Kind: spec.Kind, Visible: true}
	if spec.Visual.Visible != nil {
		layer.Visible = *spec.Visual.Visible
	}
	fields := rootFields(layer)
	fields["parentIndex"] = encodeParent(parent.ID, nextPosition(d, parent))
	fields["size"] = map[string]any{"x": spec.Bounds.Width, "y": spec.Bounds.Height}
	matrix := createdTransform(spec)
	for _, value := range matrix {
		if !finite(value) {
			return ID{}, errors.New("新图层的变换矩阵超出有效范围")
		}
	}
	fields["transform"] = encodeMatrix(matrix)
	if spec.Kind == "BOOLEAN_OPERATION" {
		operation := spec.BooleanOperation
		if operation == "" {
			operation = "UNION"
		}
		fields["booleanOperation"] = operation
	}
	if spec.Radius != 0 {
		fields["cornerRadius"] = spec.Radius
	}
	if spec.Opacity != nil {
		fields["opacity"] = *spec.Opacity
	}
	if spec.Clips {
		fields["frameMaskDisabled"] = false
	}
	if err := createdVisual(spec, fields); err != nil {
		return ID{}, err
	}
	if err := createdLayout(spec.Layout, fields); err != nil {
		return ID{}, err
	}
	if err := d.createdGridFields(ctx, spec, id, fields); err != nil {
		return ID{}, err
	}
	if spec.Kind == "TEXT" {
		if err := createdText(spec, fields); err != nil {
			return ID{}, err
		}
		if err := d.createdTextDecorations(ctx, spec.Typography.TextDecorationDetails, fields, false); err != nil {
			return ID{}, err
		}
	}
	assets, err := d.createdPaints(ctx, spec, fields)
	if err != nil {
		return ID{}, err
	}
	blobs, err := d.createdVector(ctx, spec, fields)
	if err != nil {
		return ID{}, err
	}
	if err := spec.bindings.write(fields); err != nil {
		return ID{}, err
	}
	if err := d.appendCreatedLayer(ctx, id, fields); err != nil {
		return ID{}, err
	}
	d.blobs = append(d.blobs, blobs...)
	d.keepCreatedImages(assets)
	parent.Children = append(parent.Children, id)
	if layer.Kind == "BOOLEAN_OPERATION" {
		d.invalidateBoolean(layer.ID)
	}
	d.invalidateBooleansFrom(parent)
	return id, nil
}

func validateLayerSpec(spec LayerSpec) error {
	switch spec.Kind {
	case "FRAME", "GROUP", "RECTANGLE", "ELLIPSE", "LINE", "STAR", "REGULAR_POLYGON", "VECTOR":
		return nil
	case "BOOLEAN_OPERATION":
		if spec.BooleanOperation == "" || booleanPathOp(spec.BooleanOperation) != 0 {
			return nil
		}
		return fmt.Errorf("未知 FIG 布尔运算 %q", spec.BooleanOperation)
	case "TEXT":
		if spec.FontFamily == "" || spec.FontStyle == "" || !finite(spec.FontSize) || spec.FontSize <= 0 || spec.FontSize > 2048 {
			return errors.New("新文字图层要求有效的字体和字号")
		}
		return nil
	default:
		return fmt.Errorf("当前无法创建 FIG 图层类型 %q", spec.Kind)
	}
}

func layerContainer(kind string) bool {
	switch kind {
	case "SECTION", "SYMBOL", "CANVAS", "FRAME", "GROUP", "BOOLEAN_OPERATION",
		"RECTANGLE", "ROUNDED_RECTANGLE", "ELLIPSE", "LINE", "STAR", "REGULAR_POLYGON", "VECTOR", "TEXT":
		return true
	default:
		return false
	}
}

func (d *Document) appendNode(ctx context.Context, node *Node, fields map[string]any) error {
	if d.nodeRef(node.ID) != nil {
		return fmt.Errorf("FIG 图层 ID 重复: %s", node.ID)
	}
	raw, err := d.node.Build(ctx, fields)
	if err != nil {
		return err
	}
	d.storeCreatedNode(node, raw)
	return nil
}

func (d *Document) appendCreatedLayer(ctx context.Context, id ID, fields map[string]any) error {
	if d.nodeRef(id) != nil {
		return fmt.Errorf("FIG 图层 ID 重复: %s", id)
	}
	raw, err := d.node.Build(ctx, fields)
	if err != nil {
		return err
	}
	node, err := d.decodeCreatedLayer(ctx, raw)
	if err != nil {
		return err
	}
	d.storeCreatedNode(node, raw)
	return nil
}

func (d *Document) decodeCreatedLayer(ctx context.Context, raw []byte) (*Node, error) {
	var encoded []kiwi.EncodedField
	if err := d.node.Visit(ctx, raw, func(field *kiwi.Field, value []byte) error {
		encoded = append(encoded, kiwi.EncodedField{Field: field, Data: value})
		return nil
	}); err != nil {
		return nil, err
	}
	node, removed, err := readNode(ctx, encoded)
	if err != nil {
		return nil, err
	}
	if node == nil || removed {
		return nil, errors.New("新图层的 FIG 记录无效")
	}
	return node, nil
}

func (d *Document) storeCreatedNode(node *Node, raw []byte) {
	node.recordIndex = len(d.records)
	d.records = append(d.records, raw)
	d.nodes[node.ID] = node
	d.order = append(d.order, node.ID)
	if node.Kind == "CONNECTOR" {
		d.connectorIDs = append(d.connectorIDs, node.ID)
	}
	if node.ID.Session == 1 {
		d.nextLocal = max(d.nextLocal, node.ID.Local)
	}
	d.edited = true
}

func (d *Document) allocateID() (ID, error) {
	if d.nextLocal == math.MaxUint32 {
		return ID{}, errors.New("FIG 图层 ID 空间耗尽")
	}
	d.nextLocal++
	return ID{Session: 1, Local: d.nextLocal}, nil
}

func rootFields(node Node) map[string]any {
	return map[string]any{"guid": encodeID(node.ID), "phase": "CREATED", "type": node.Kind, "name": node.Name, "visible": node.Visible}
}

func encodeID(id ID) map[string]any {
	return map[string]any{"sessionID": id.Session, "localID": id.Local}
}

func encodeParent(id ID, position string) map[string]any {
	return map[string]any{"guid": encodeID(id), "position": position}
}

func encodeMatrix(m [6]float32) map[string]any {
	return map[string]any{"m00": m[0], "m01": m[1], "m02": m[2], "m10": m[3], "m11": m[4], "m12": m[5]}
}

func solidPaint(c Color) map[string]any {
	return map[string]any{
		"type": "SOLID", "color": map[string]any{"r": c.R, "g": c.G, "b": c.B, "a": c.A},
		"opacity": float32(1), "visible": true,
	}
}

func validColor(c Color) bool {
	for _, value := range [...]float32{c.R, c.G, c.B, c.A} {
		if !finite(value) || value < 0 || value > 1 {
			return false
		}
	}
	return true
}

func validBounds(bounds Bounds) bool {
	return finite(bounds.X) && finite(bounds.Y) && finite(bounds.Width) && finite(bounds.Height) &&
		bounds.Width >= 0 && bounds.Height >= 0
}

func finite(value float32) bool {
	return !math.IsNaN(float64(value)) && !math.IsInf(float64(value), 0)
}

func nextPosition(d *Document, parent *Node) string {
	if len(parent.Children) == 0 {
		return "!!!!"
	}
	last := d.nodeRef(parent.Children[len(parent.Children)-1]).Position
	key := []byte(last)
	for i := len(key) - 1; i >= 0; i-- {
		if key[i] >= '!' && key[i] < '~' {
			key[i]++
			for j := i + 1; j < len(key); j++ {
				key[j] = '!'
			}
			return string(key)
		}
	}
	return last + "!!!!"
}

func deflateSchema(data []byte) ([]byte, error) {
	var output bytes.Buffer
	encoder, err := flate.NewWriter(&output, flate.BestSpeed)
	if err != nil {
		return nil, err
	}
	if _, err := encoder.Write(data); err != nil {
		encoder.Close()
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}
