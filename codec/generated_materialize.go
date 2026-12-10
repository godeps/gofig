package codec

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"

	"github.com/godeps/gofig/codec/kiwi"
)

// IsGeneratedFrame 判断源记录是否拥有 FigJam 模板子层。
func (n Node) IsGeneratedFrame() bool {
	switch n.Kind {
	case "STICKY", "SHAPE_WITH_TEXT", "CONNECTOR":
		return true
	default:
		return false
	}
}

// GeneratedFrameEdit 描述显式结构编辑时要写入的普通框架与模板子层。
type GeneratedFrameEdit struct {
	Surface map[string]any
	Layout  LayerLayout
	Layers  []GeneratedLayer
}

// GeneratedLayer 描述从一个 FigJam 模板槽生成的普通源记录。
type GeneratedLayer struct {
	Slot           *uint32 // 仅对模板公开的槽记录设置。
	Kind, Name     string
	Fields         map[string]any
	Bounds         Bounds
	Transform      [6]float32
	Paths          []GeometryPath
	StrokeOutlines any
	ExportCaps     []GeneratedLayer // 仅在连接线导出的临时投影中使用。
}

// MaterializeGeneratedFrame 在现有编辑事务内将模板槽提升为真实子记录，保留宿主 GUID 和层序。
func (d *Document) MaterializeGeneratedFrame(ctx context.Context, id ID, edit GeneratedFrameEdit, slots map[uint32]ID) error {
	owner := d.nodeRef(id)
	if owner == nil || !owner.IsGeneratedFrame() || len(owner.Children) != 0 {
		return errors.New("FIG 图层不是完整的生成框架")
	}
	if len(d.records)+len(edit.Layers) > kiwi.MaxNodeRecords || d.parentDepth(id) >= 256 {
		return kiwi.ErrLimit
	}
	if err := d.checkPlacedBooleanEdits(ctx, d.nodeRef(owner.Parent)); err != nil {
		return err
	}
	fields := make(map[string]any, len(edit.Surface)+8)
	maps.Copy(fields, edit.Surface)
	fields["type"], fields["frameMaskDisabled"] = "FRAME", true
	if err := d.VisitFields(ctx, id, func(field *kiwi.Field, _ []byte) error {
		switch field.Name {
		case "nodeGenerationData", "derivedImmutableFrameData", "hideAuthor",
			"shapeWithTextType", "shapeUserHeight", "shapeTruncates":
			fields[field.Name] = nil
		default:
			if owner.Kind == "CONNECTOR" && generatedConnectorField(field.Name) {
				fields[field.Name] = nil
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if err := createdLayout(edit.Layout, fields); err != nil {
		return err
	}
	raw, err := d.encodePatch(ctx, owner, fields)
	if err != nil {
		return err
	}
	parent, err := d.decodeCreatedLayer(ctx, raw)
	if err != nil {
		return err
	}
	parent.recordIndex = owner.recordIndex
	d.nodes[id], d.records[owner.recordIndex] = parent, raw
	delete(d.generatedAppearance, id)
	d.connectorIDs = slices.DeleteFunc(d.connectorIDs, func(connector ID) bool { return connector == id })
	d.edited = true
	remaining := len(slots)
	for _, layer := range edit.Layers {
		id := generatedLayerID(layer, slots)
		if id != (ID{}) {
			remaining--
		}
		child, err := d.appendGeneratedLayer(ctx, parent, layer, id)
		if err != nil {
			return err
		}
		parent.Children = append(parent.Children, child)
	}
	if remaining != 0 {
		return errors.New("FIG 生成图层缺少对应的模板槽")
	}
	d.invalidateBooleansAbove(parent)
	return nil
}

// ReserveGeneratedLayerID 从正常图层序列保留会话槽 ID，暂不创建记录。
func (d *Document) ReserveGeneratedLayerID() (ID, error) {
	return d.allocateID()
}

// ProjectGeneratedLayers 为本次查询建立只含目标槽的投影，宿主及其物理子层列表保持原样。
func (d *Document) ProjectGeneratedLayers(ctx context.Context, owner ID, layers []GeneratedLayer, slots map[uint32]ID) (*Document, error) {
	view := *d
	err := view.Edit(func(draft *Document) error {
		parent := draft.nodeRef(owner)
		if parent == nil || !parent.IsGeneratedFrame() {
			return errors.New("FIG 生成图层的宿主不存在")
		}
		count := len(slots)
		for _, layer := range layers {
			if generatedLayerID(layer, slots) != (ID{}) {
				count += len(layer.ExportCaps)
			}
		}
		if len(draft.records)+count > kiwi.MaxNodeRecords {
			return kiwi.ErrLimit
		}
		remaining := len(slots)
		for _, layer := range layers {
			id := generatedLayerID(layer, slots)
			if id == (ID{}) {
				continue
			}
			if _, err := draft.appendGeneratedLayer(ctx, parent, layer, id); err != nil {
				return err
			}
			line := draft.nodeRef(id)
			for _, cap := range layer.ExportCaps {
				capID, err := draft.appendGeneratedLayer(ctx, line, cap, ID{})
				if err != nil {
					return err
				}
				line.Children = append(line.Children, capID)
			}
			remaining--
		}
		if remaining != 0 {
			return errors.New("FIG 生成图层缺少对应的模板槽")
		}
		return nil
	})
	return &view, err
}

func generatedLayerID(layer GeneratedLayer, slots map[uint32]ID) ID {
	if layer.Slot == nil {
		return ID{}
	}
	return slots[*layer.Slot]
}

func (d *Document) appendGeneratedLayer(ctx context.Context, parent *Node, layer GeneratedLayer, id ID) (ID, error) {
	if id == (ID{}) {
		if d.nextLocal == math.MaxUint32 {
			return ID{}, errors.New("FIG 图层 ID 空间耗尽")
		}
		id = ID{Session: 1, Local: d.nextLocal + 1}
	} else if id.Session != 1 || id.Local > d.nextLocal || d.nodeRef(id) != nil {
		return ID{}, errors.New("FIG 生成图层 ID 无效或已被使用")
	}
	// 槽记录没有自身 GUID 或父层。文字、样式引用和缓存仍引用原归档的资源。
	fields := make(map[string]any, len(layer.Fields)+7)
	for name, value := range layer.Fields {
		if d.node.Field(name) != nil {
			fields[name] = value
		}
	}
	fields["guid"], fields["phase"], fields["type"] = encodeID(id), "CREATED", layer.Kind
	if _, found := fields["name"]; !found {
		fields["name"] = layer.Name
	}
	if _, found := fields["visible"]; !found {
		fields["visible"] = true
	}
	fields["size"] = map[string]any{"x": layer.Bounds.Width, "y": layer.Bounds.Height}
	fields["transform"] = encodeMatrix(layer.Transform)
	fields["parentIndex"] = encodeParent(parent.ID, nextPosition(d, parent))
	var blobs [][]byte
	if len(layer.Paths) != 0 {
		network, err := networkFromGeneratedPaths(ctx, layer.Paths)
		if err != nil {
			return ID{}, err
		}
		var stroke *LayerStroke
		if layer.StrokeOutlines == nil {
			stroke, err = generatedVectorStroke(fields)
			if err != nil {
				return ID{}, err
			}
		}
		blobs, err = d.encodeNewVector(ctx, network, layer.Bounds, stroke, fields)
		if err != nil {
			return ID{}, err
		}
	}
	if layer.StrokeOutlines != nil {
		fields["strokeGeometry"] = layer.StrokeOutlines
	}
	if err := d.appendCreatedLayer(ctx, id, fields); err != nil {
		return ID{}, err
	}
	d.blobs = append(d.blobs, blobs...)
	return id, nil
}

func generatedVectorStroke(fields map[string]any) (*LayerStroke, error) {
	paints, _ := fields["strokePaints"].([]any)
	weight, _ := fields["strokeWeight"].(float32)
	if weight == 0 || len(paints) == 0 && fields["styleIdForStrokeFill"] == nil {
		return nil, nil
	}
	stroke := LayerStroke{Weight: weight}
	stroke.Align, _ = fields["strokeAlign"].(string)
	stroke.Cap, _ = fields["strokeCap"].(string)
	stroke.Join, _ = fields["strokeJoin"].(string)
	values, _ := fields["dashPattern"].([]any)
	var err error
	stroke.Dashes, err = scaledDashPattern(values, 1)
	if err != nil {
		return nil, err
	}
	return &stroke, nil
}

// 模板路径已经过圆角、标签断口和端帽计算。写成普通可编辑网络时保留曲线和绕行规则。
func networkFromGeneratedPaths(ctx context.Context, paths []GeometryPath) (*VectorNetwork, error) {
	network := &VectorNetwork{}
	for _, path := range paths {
		data := path.Commands
		if err := validatePath(ctx, data); err != nil {
			return nil, err
		}
		region := VectorRegion{WindingRule: path.WindingRule}
		var start, previous uint32
		var hasStart bool
		var loop []uint32
		add := func(point VectorPoint) uint32 {
			network.Vertices = append(network.Vertices, VectorVertex{VectorPoint: point})
			return uint32(len(network.Vertices) - 1)
		}
		for len(data) != 0 {
			op := data[0]
			size := [...]int{1, 9, 9, 17, 25}[op]
			point := func(offset int) VectorPoint {
				return VectorPoint{
					X: float64(math.Float32frombits(binary.LittleEndian.Uint32(data[offset:]))),
					Y: float64(math.Float32frombits(binary.LittleEndian.Uint32(data[offset+4:]))),
				}
			}
			switch op {
			case 1:
				if len(loop) != 0 {
					return nil, errors.New("FIG 填充路径未闭合")
				}
				start = add(point(1))
				previous = start
				hasStart = true
			case 0, 2, 3, 4:
				if !hasStart {
					return nil, errors.New("FIG 路径缺少起点")
				}
				next := start
				var incoming, outgoing VectorPoint
				v := network.Vertices[previous].VectorPoint
				if op != 0 {
					end := point(size - 8)
					if path.WindingRule == "NONE" || end != network.Vertices[start].VectorPoint || len(data) == size || data[size] != 0 {
						next = add(end)
					}
					if op >= 3 {
						p, q := point(1), point(size-16)
						outgoing, incoming = VectorPoint{X: p.X - v.X, Y: p.Y - v.Y}, VectorPoint{X: q.X - end.X, Y: q.Y - end.Y}
						if op == 3 {
							outgoing.X, outgoing.Y = outgoing.X*2/3, outgoing.Y*2/3
							incoming.X, incoming.Y = incoming.X*2/3, incoming.Y*2/3
						}
					}
				}
				if op != 0 || previous != start {
					if path.WindingRule != "NONE" {
						loop = append(loop, uint32(len(network.Segments)))
					}
					network.Segments = append(network.Segments, VectorSegment{
						Start: previous, End: next, TangentStart: outgoing, TangentEnd: incoming,
					})
				}
				previous = next
				if op == 0 && len(loop) != 0 {
					region.Loops = append(region.Loops, loop)
					loop = nil
				}
			}
			data = data[size:]
		}
		if len(loop) != 0 {
			return nil, errors.New("FIG 填充路径未闭合")
		}
		if len(region.Loops) != 0 {
			network.Regions = append(network.Regions, region)
		}
	}
	if len(network.Segments) == 0 {
		return nil, fmt.Errorf("FIG 生成图层没有可编辑边")
	}
	return network, nil
}
