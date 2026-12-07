package codec

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/godeps/gofig/codec/kiwi"
)

// VectorPoint 是原生矢量顶点或切线的局部坐标。
type VectorPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// VectorVertex 保存编辑器用到的单个矢量顶点。
type VectorVertex struct {
	VectorPoint
	HandleMirroring string         `json:"handleMirroring"`
	StrokeCap       string         `json:"strokeCap,omitempty"`
	StrokeJoin      string         `json:"strokeJoin,omitempty"`
	CornerRadius    *float32       `json:"cornerRadius,omitempty"`
	StrokeStyle     map[string]any `json:"-"`
}

// VectorSegment 是连接两个矢量顶点的线段或贝塞尔曲线。
type VectorSegment struct {
	Start        uint32         `json:"start"`
	End          uint32         `json:"end"`
	TangentStart VectorPoint    `json:"tangentStart"`
	TangentEnd   VectorPoint    `json:"tangentEnd"`
	StrokeStyle  map[string]any `json:"-"`
}

// VectorRegion 保存区域的环路、填充规则和样式。
type VectorRegion struct {
	WindingRule string         `json:"windingRule"`
	Loops       [][]uint32     `json:"loops"`
	Paints      []Paint        `json:"-"`
	FillStyle   map[string]any `json:"-"`
	StrokeStyle map[string]any `json:"-"`
	styleID     uint32
}

// VectorNetwork 是 FIG 路径可编辑的顶点、边和填充区域。
type VectorNetwork struct {
	Vertices         []VectorVertex  `json:"vertices"`
	Segments         []VectorSegment `json:"segments"`
	Regions          []VectorRegion  `json:"regions"`
	SourceBlob       uint32          `json:"-"`
	SourceSize       VectorPoint     `json:"-"`
	TextStartSegment uint32          `json:"-"`
	styles           map[uint32]vectorStyle
}

// HasStrokeStyleReferences 表示网络中有独立引用共享描边样式的元素。
func (n *VectorNetwork) HasStrokeStyleReferences() bool {
	return n.hasStrokeReference(func(ref map[string]any) bool { return ref != nil })
}

// HasActiveStrokeStyles distinguishes an independent paint from a recorded clear.
// The original clear remains available on the vertex, segment or region.
func (n *VectorNetwork) HasActiveStrokeStyles() bool {
	return n.hasStrokeReference(activeVectorStyleReference)
}

func (n *VectorNetwork) hasStrokeReference(match func(map[string]any) bool) bool {
	return slices.ContainsFunc(n.Vertices, func(v VectorVertex) bool { return match(v.StrokeStyle) }) ||
		slices.ContainsFunc(n.Segments, func(s VectorSegment) bool { return match(s.StrokeStyle) }) ||
		slices.ContainsFunc(n.Regions, func(r VectorRegion) bool { return match(r.StrokeStyle) })
}

type vectorStyle struct {
	vertex    VectorVertex
	fills     []Paint
	fillStyle map[string]any
}

// VectorNetwork 解析图层的可编辑网络，并按 FIG 保存的尺寸归一化。
func (d *Document) VectorNetwork(ctx context.Context, id ID) (*VectorNetwork, error) {
	return d.vectorNetwork(ctx, id, true)
}

// TextPathNetwork 返回沿路径排版的原始网络及路径参考尺寸。
func (d *Document) TextPathNetwork(ctx context.Context, id ID) (*VectorNetwork, error) {
	return d.vectorNetwork(ctx, id, false)
}

func (d *Document) vectorNetwork(ctx context.Context, id ID, scaled bool) (*VectorNetwork, error) {
	node, ok := d.Node(id)
	if !ok {
		return nil, errors.New("矢量图层不存在")
	}
	var network *kiwi.Field
	var raw []byte
	pathText := node.Kind == "TEXT_PATH"
	if err := d.VisitFields(ctx, id, func(field *kiwi.Field, encoded []byte) error {
		switch field.Name {
		case "vectorData":
			network, raw = field, encoded
		case "textPathStart":
			// 发布的编辑器会在改字后的普通 TEXT 里保留旧路径网络及起点标记。
			pathText = pathText || node.Kind == "TEXT"
		}
		return nil
	}); err != nil || network == nil {
		return nil, err
	}
	var target VectorPoint
	if scaled {
		target = VectorPoint{X: float64(node.Width), Y: float64(node.Height)}
	}
	return d.readVectorData(ctx, network, raw, target, pathText)
}

func (d *Document) readVectorData(ctx context.Context, field *kiwi.Field, encoded []byte, target VectorPoint, textPath bool) (*VectorNetwork, error) {
	var index *uint32
	var size Node
	styles := make(map[uint32]vectorStyle)
	err := visitRecord(ctx, field, encoded, func(item *kiwi.Field, raw []byte) error {
		switch item.Name {
		case "vectorNetworkBlob":
			value, err := readScalar[uint32](ctx, item, raw)
			index = &value
			return err
		case "normalizedSize":
			return readSize(ctx, &size, item, raw)
		case "styleOverrideTable":
			return item.VisitRecords(ctx, raw, func(def *kiwi.Definition, entry []byte) error {
				if len(styles) >= 20_000 {
					return kiwi.ErrLimit
				}
				styleID, style, err := readVectorStyle(ctx, def, entry)
				if err != nil {
					return err
				}
				styles[styleID] = style
				return nil
			})
		default:
			return errors.New("FIG 矢量记录包含额外属性")
		}
	})
	if err != nil || index == nil {
		return nil, err
	}
	if uint64(*index) >= uint64(len(d.blobs)) {
		return nil, errors.New("FIG 矢量网络引用不存在的 Blob")
	}
	scale := VectorPoint{X: 1, Y: 1}
	if target.X > 0 && size.Width > 0 {
		scale.X = target.X / float64(size.Width)
	}
	if target.Y > 0 && size.Height > 0 {
		scale.Y = target.Y / float64(size.Height)
	}
	network, err := decodeVectorNetwork(ctx, d.blobs[*index], styles, scale, textPath)
	if err != nil {
		return nil, err
	}
	network.SourceBlob = *index
	network.SourceSize = VectorPoint{X: float64(size.Width), Y: float64(size.Height)}
	return network, nil
}

func readVectorStyle(ctx context.Context, def *kiwi.Definition, entry []byte) (uint32, vectorStyle, error) {
	var id uint32
	var style vectorStyle
	err := def.Visit(ctx, entry, func(field *kiwi.Field, raw []byte) error {
		var err error
		switch field.Name {
		case "styleID":
			id, err = readScalar[uint32](ctx, field, raw)
		case "handleMirroring":
			style.vertex.HandleMirroring, err = readEnum(ctx, field, raw)
		case "strokeCap":
			style.vertex.StrokeCap, err = readEnum(ctx, field, raw)
		case "strokeJoin":
			style.vertex.StrokeJoin, err = readEnum(ctx, field, raw)
		case "strokeCapSize", "cornerSmoothing":
			// 端点尺寸及拐角平滑保留在原记录和已保存的轮廓中。
		case "cornerRadius":
			value, readErr := readScalar[float32](ctx, field, raw)
			style.vertex.CornerRadius, err = &value, readErr
		case "styleIdForFill", "styleIdForStrokeFill":
			value, readErr := field.DecodeValue(ctx, raw, 1024)
			ref, _ := value.(map[string]any)
			if field.Name == "styleIdForFill" {
				style.fillStyle = ref
			} else {
				style.vertex.StrokeStyle = ref
			}
			err = readErr
		case "fillPaints":
			style.fills = make([]Paint, 0)
			err = field.VisitRecords(ctx, raw, func(paintDef *kiwi.Definition, paintRaw []byte) error {
				if len(style.fills) >= 64 {
					return kiwi.ErrLimit
				}
				paint, err := readPaint(ctx, paintDef, paintRaw)
				style.fills = append(style.fills, paint)
				return err
			})
		default:
			return fmt.Errorf("FIG 矢量样式包含未支持的字段 %q", field.Name)
		}
		return err
	})
	return id, style, err
}

type vectorReader struct {
	data  []byte
	scale VectorPoint
}

func (r *vectorReader) word() uint32 {
	value := binary.LittleEndian.Uint32(r.data)
	r.data = r.data[4:]
	return value
}

func (r *vectorReader) point() VectorPoint {
	// 源坐标以 float32 保存，归一化后的可编辑坐标保留计算精度。
	return VectorPoint{X: float64(math.Float32frombits(r.word())) * r.scale.X, Y: float64(math.Float32frombits(r.word())) * r.scale.Y}
}

// VectorNetworkSource identifies the validated archive coordinates used by an occurrence.
// In particular, a saved instance vector can refer to a different blob than its component.
type VectorNetworkSource struct {
	Blob uint32
	Size VectorPoint
}

func (n *VectorNetwork) CoordinateSource() VectorNetworkSource {
	return VectorNetworkSource{Blob: n.SourceBlob, Size: n.SourceSize}
}

// PlaceVectorCoordinates reads normalized vertices and tangents at the final placed size.
// Caller-owned slices keep the topology and styles from the validated network.
func (d *Document) PlaceVectorCoordinates(ctx context.Context, source VectorNetworkSource, size VectorPoint, vertices []VectorVertex, segments []VectorSegment) error {
	data, ok := d.Blob(source.Blob)
	if !ok || len(data) < 12 || len(data) > 16<<20 {
		return errors.New("FIG 矢量坐标源不可用")
	}
	scale := VectorPoint{X: 1, Y: 1}
	if source.Size.X > 0 && size.X > 0 {
		scale.X = size.X / source.Size.X
	}
	if source.Size.Y > 0 && size.Y > 0 {
		scale.Y = size.Y / source.Size.Y
	}
	r := vectorReader{data: data, scale: scale}
	nv, ns := r.word(), r.word()
	r.word()
	if uint64(nv) != uint64(len(vertices)) || uint64(ns) != uint64(len(segments)) || uint64(nv)*12+uint64(ns)*28 > uint64(len(r.data)) {
		return errors.New("FIG 矢量坐标与现有网络不匹配")
	}
	for i := range vertices {
		r.word() // vertex style
		point := r.point()
		if !validVectorPoint(point) {
			return errors.New("缩放后 FIG 矢量顶点超出有效范围")
		}
		vertices[i].VectorPoint = point
		if i&1023 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
	}
	for i := range segments {
		r.word() // segment style
		start := r.word()
		a := r.point()
		end := r.word()
		b := r.point()
		if start != segments[i].Start || end != segments[i].End || !validVectorPoint(a) || !validVectorPoint(b) {
			return errors.New("FIG 矢量边或缩放后切线无效")
		}
		segments[i].TangentStart, segments[i].TangentEnd = a, b
		if i&1023 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

func decodeVectorNetwork(ctx context.Context, data []byte, styles map[uint32]vectorStyle, scale VectorPoint, textPath bool) (*VectorNetwork, error) {
	if len(data) < 12 || len(data) > 16<<20 || math.IsNaN(scale.X) || math.IsNaN(scale.Y) || math.IsInf(scale.X, 0) || math.IsInf(scale.Y, 0) {
		return nil, errors.New("FIG 矢量网络大小或比例无效")
	}
	r := vectorReader{data: data, scale: scale}
	vertices, segments, regions := r.word(), r.word(), r.word()
	if vertices > 200_000 || segments > 200_000 || regions > 20_000 ||
		int64(vertices)*12+int64(segments)*28+int64(regions)*8 > int64(len(r.data)) {
		return nil, kiwi.ErrLimit
	}
	result := &VectorNetwork{
		Vertices: make([]VectorVertex, 0, vertices), Segments: make([]VectorSegment, 0, segments),
		Regions: make([]VectorRegion, 0, regions),
		styles:  styles,
	}
	for index := range vertices {
		style, err := vectorStyleAt(styles, r.word())
		if err != nil {
			return nil, err
		}
		vertex := style.vertex
		vertex.VectorPoint = r.point()
		if vertex.HandleMirroring == "" {
			vertex.HandleMirroring = "NONE"
		}
		if !validVectorPoint(vertex.VectorPoint) {
			return nil, errors.New("FIG 矢量顶点坐标无效")
		}
		result.Vertices = append(result.Vertices, vertex)
		if index&1023 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	const textPathStart = 0x1ffffff
	var hasStart bool
	for index := range segments {
		styleID := r.word()
		if textPath && styleID&textPathStart == textPathStart {
			if !hasStart {
				result.TextStartSegment, hasStart = index, true
			}
			styleID = 0
		}
		style, err := vectorStyleAt(styles, styleID)
		if err != nil {
			return nil, err
		}
		segment := VectorSegment{Start: r.word(), TangentStart: r.point(), End: r.word(), TangentEnd: r.point(), StrokeStyle: style.vertex.StrokeStyle}
		if segment.Start >= vertices || segment.End >= vertices ||
			!validVectorPoint(segment.TangentStart) || !validVectorPoint(segment.TangentEnd) {
			return nil, errors.New("FIG 矢量边引用或切线无效")
		}
		result.Segments = append(result.Segments, segment)
		if index&1023 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	for range regions {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		region, err := r.region(styles, segments)
		if err != nil {
			return nil, err
		}
		result.Regions = append(result.Regions, region)
	}
	if len(r.data) != 0 {
		return nil, errors.New("FIG 矢量网络包含未知的尾部属性")
	}
	return result, nil
}

func (r *vectorReader) region(styles map[uint32]vectorStyle, segments uint32) (VectorRegion, error) {
	if len(r.data) < 8 {
		return VectorRegion{}, errors.New("FIG 矢量区域不完整")
	}
	flags, count := r.word(), r.word()
	if count > 20_000 || uint64(count)*4 > uint64(len(r.data)) {
		return VectorRegion{}, kiwi.ErrLimit
	}
	styleID := flags >> 1
	style, err := vectorStyleAt(styles, styleID)
	if err != nil {
		return VectorRegion{}, err
	}
	region := VectorRegion{
		WindingRule: "EVENODD", Loops: make([][]uint32, 0, count), Paints: style.fills,
		FillStyle: style.fillStyle, StrokeStyle: style.vertex.StrokeStyle, styleID: styleID,
	}
	if flags&1 != 0 {
		region.WindingRule = "NONZERO"
	}
	for range count {
		if len(r.data) < 4 {
			return VectorRegion{}, errors.New("FIG 矢量环路不完整")
		}
		size := r.word()
		if size > 200_000 || uint64(size)*4 > uint64(len(r.data)) {
			return VectorRegion{}, kiwi.ErrLimit
		}
		loop := make([]uint32, 0, size)
		for range size {
			index := r.word()
			if index >= segments {
				return VectorRegion{}, errors.New("FIG 矢量环路引用不存在的边")
			}
			loop = append(loop, index)
		}
		region.Loops = append(region.Loops, loop)
	}
	return region, nil
}

func validVectorPoint(point VectorPoint) bool {
	return math.Abs(point.X) <= 1e9 && math.Abs(point.Y) <= 1e9
}

func vectorStyleAt(styles map[uint32]vectorStyle, id uint32) (vectorStyle, error) {
	style, found := styles[id]
	if id != 0 && !found {
		return style, fmt.Errorf("FIG 矢量网络引用不存在的 styleID %d", id)
	}
	return style, nil
}
