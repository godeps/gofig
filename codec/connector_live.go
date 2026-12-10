package codec

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/godeps/gofig/codec/kiwi"
)

var unsetConnectorTarget = ID{Session: math.MaxUint32, Local: math.MaxUint32}

type liveConnectorEndpoint struct {
	target   ID
	bound    bool
	magnet   string
	position VectorPoint
}

type liveConnectorSource struct {
	ends    [2]liveConnectorEndpoint
	caps    [2]string
	line    string
	weight  float64
	elbow   []connectorControl
	bezier  []connectorControl
	derived connectorSlot
}

type connectorSlot struct {
	def *kiwi.Definition
	raw []byte
}

// LiveConnectorNetwork 返回未切割的可编辑中心线。顶点和切线使用连接线当前局部坐标，
// 包围盒使用父层坐标。路径保留附着端的退让距离，不含端帽、圆角、虚线和标签几何。
func (d *Document) LiveConnectorNetwork(ctx context.Context, id ID) (*VectorNetwork, Bounds, error) {
	node, route, err := d.connectorRouteAt(ctx, id)
	if err != nil {
		return nil, Bounds{}, err
	}
	return route.network(node.Transform)
}

// LiveConnectorEnds 返回可编辑中心线两端在连接线父层中的坐标，包含附着端的退让距离。
func (d *Document) LiveConnectorEnds(ctx context.Context, id ID) ([2]VectorPoint, error) {
	_, route, err := d.connectorRouteAt(ctx, id)
	if err != nil {
		return [2]VectorPoint{}, err
	}
	return [2]VectorPoint{route.points[0], route.points[len(route.points)-1]}, nil
}

func (d *Document) connectorRouteAt(ctx context.Context, id ID) (*Node, connectorRoute, error) {
	if err := ctx.Err(); err != nil {
		return nil, connectorRoute{}, err
	}
	node := d.nodeRef(id)
	if node == nil || node.Kind != "CONNECTOR" || !node.HasParent || d.nodeRef(node.Parent) == nil {
		return nil, connectorRoute{}, fmt.Errorf("FIG 连接线 %s 不存在或缺少父层", id)
	}
	source, err := d.readLiveConnector(ctx, id)
	if err != nil {
		return nil, connectorRoute{}, fmt.Errorf("FIG 连接线 %s: %w", id, err)
	}
	route, err := d.liveConnectorRoute(ctx, node, source)
	if err != nil {
		return nil, connectorRoute{}, fmt.Errorf("FIG 连接线 %s: %w", id, err)
	}
	return node, route, nil
}

func (d *Document) readLiveConnector(ctx context.Context, id ID) (liveConnectorSource, error) {
	source := liveConnectorSource{line: "ELBOWED", weight: 4, caps: [2]string{"ROUND", "ARROW_LINES"}}
	var ends [2]bool
	var lineSlot connectorSlot
	err := d.VisitFields(ctx, id, func(field *kiwi.Field, raw []byte) error {
		var err error
		switch field.Name {
		case "connectorStart":
			source.ends[0], ends[0] = liveConnectorEndpoint{}, true
			err = readLiveConnectorEndpoint(ctx, field, raw, &source.ends[0])
		case "connectorEnd":
			source.ends[1], ends[1] = liveConnectorEndpoint{}, true
			err = readLiveConnectorEndpoint(ctx, field, raw, &source.ends[1])
		case "connectorLineStyle":
			source.line, err = readEnum(ctx, field, raw)
			if err == nil && source.line != "ELBOWED" && source.line != "STRAIGHT" && source.line != "CURVED" {
				err = fmt.Errorf("不支持线型 %q", source.line)
			}
		case "connectorStartCap", "connectorEndCap":
			index := 0
			if field.Name == "connectorEndCap" {
				index = 1
			}
			source.caps[index], err = readEnum(ctx, field, raw)
			if err == nil && connectorGapTable(source.caps[index], index) == nil {
				err = fmt.Errorf("不支持端帽 %q", source.caps[index])
			}
		case "connectorType":
			kind, kindErr := readEnum(ctx, field, raw)
			if kindErr != nil {
				return kindErr
			}
			if kind != "MANUAL" {
				return fmt.Errorf("不支持连接线类型 %q", kind)
			}
		case "connectorVersion":
			version, versionErr := readScalar[int32](ctx, field, raw)
			if versionErr != nil {
				return versionErr
			}
			if version != 1 {
				return fmt.Errorf("不支持连接线版本 %d", version)
			}
		case "connectorControlPoints":
			source.elbow, err = readConnectorControls(ctx, field, raw, true)
		case "connectorBezierControlPoints":
			source.bezier, err = readConnectorControls(ctx, field, raw, false)
		case "nodeGenerationData":
			lineSlot, err = readConnectorLineSlot(ctx, field, raw)
		case "derivedImmutableFrameData":
			source.derived, err = readConnectorLineSlot(ctx, field, raw)
		}
		return err
	})
	if err != nil {
		return source, err
	}
	if !ends[0] || !ends[1] {
		return source, errors.New("缺少 connectorStart 或 connectorEnd")
	}
	if len(source.bezier) != 0 && len(source.bezier) != 2 {
		return source, errors.New("曲线要求两个贝塞尔控制点")
	}
	weight, _, err := connectorStroke(ctx, source.derived, float32(source.weight))
	if err == nil {
		weight, _, err = connectorStroke(ctx, lineSlot, weight)
	}
	if err == nil && (!finite(weight) || weight < 0) {
		err = errors.New("连接线描边粗细无效")
	}
	source.weight = float64(weight)
	return source, err
}

func readLiveConnectorEndpoint(ctx context.Context, field *kiwi.Field, raw []byte, endpoint *liveConnectorEndpoint) error {
	endpoint.magnet = "NONE"
	var positionSet bool
	err := visitRecord(ctx, field, raw, func(field *kiwi.Field, raw []byte) error {
		switch field.Name {
		case "endpointNodeID":
			id, err := readID(ctx, field, raw)
			endpoint.target, endpoint.bound = id, id != unsetConnectorTarget
			return err
		case "magnet":
			magnet, err := readEnum(ctx, field, raw)
			endpoint.magnet = magnet
			return err
		case "position":
			point, err := readConnectorPoint(ctx, field, raw)
			endpoint.position, positionSet = point, true
			return err
		case "relativePosition":
			point, err := readConnectorPoint(ctx, field, raw)
			if err == nil && point != (VectorPoint{}) {
				err = errors.New("不支持非零的端点 relativePosition")
			}
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	switch endpoint.magnet {
	case "NONE", "ABSOLUTE":
		if !positionSet {
			return errors.New("固定端点缺少 position")
		}
	case "AUTO", "AUTO_HORIZONTAL", "TOP", "RIGHT", "BOTTOM", "LEFT", "CENTER":
		if !endpoint.bound {
			return fmt.Errorf("磁点 %q 缺少目标", endpoint.magnet)
		}
	default:
		return fmt.Errorf("不支持端点磁点 %q", endpoint.magnet)
	}
	if !endpoint.bound && endpoint.magnet != "NONE" {
		return fmt.Errorf("自由端点不能使用磁点 %q", endpoint.magnet)
	}
	return nil
}

func readConnectorPoint(ctx context.Context, field *kiwi.Field, raw []byte) (VectorPoint, error) {
	var node Node
	err := readSize(ctx, &node, field, raw)
	if err == nil && (!finite(node.Width) || !finite(node.Height)) {
		err = fmt.Errorf("连接线 %s 坐标无效", field.Name)
	}
	return VectorPoint{X: float64(node.Width), Y: float64(node.Height)}, err
}

func readConnectorControls(ctx context.Context, field *kiwi.Field, raw []byte, hasAxis bool) ([]connectorControl, error) {
	var controls []connectorControl
	err := field.VisitRecords(ctx, raw, func(def *kiwi.Definition, raw []byte) error {
		if len(controls) >= 4096 {
			return kiwi.ErrLimit
		}
		var point, axis VectorPoint
		var positionSet bool
		if err := def.Visit(ctx, raw, func(field *kiwi.Field, raw []byte) error {
			var err error
			switch field.Name {
			case "position":
				point, err = readConnectorPoint(ctx, field, raw)
				positionSet = true
			case "axis":
				axis, err = readConnectorPoint(ctx, field, raw)
			}
			return err
		}); err != nil {
			return err
		}
		if !positionSet || hasAxis && (axis.X == 0) == (axis.Y == 0) {
			return fmt.Errorf("连接线 %s 的控制点缺少位置或有效的正交轴", field.Name)
		}
		controls = append(controls, connectorControl{point: point, horizontal: axis.X != 0})
		return nil
	})
	return controls, err
}

func readConnectorLineSlot(ctx context.Context, field *kiwi.Field, raw []byte) (connectorSlot, error) {
	var result connectorSlot
	err := visitRecord(ctx, field, raw, func(field *kiwi.Field, data []byte) error {
		if field.Name != "overrides" {
			return nil
		}
		return field.VisitRecords(ctx, data, func(def *kiwi.Definition, raw []byte) error {
			path, err := lookupField(ctx, def, raw, "guidPath")
			if err != nil || path == nil {
				return err
			}
			field := def.Field("guidPath")
			slot, err := connectorLinePath(ctx, field, path)
			if err != nil || !slot {
				return err
			}
			if result.raw != nil {
				return errors.New("FigJam 连接线的线条生成槽重复")
			}
			result = connectorSlot{def: def, raw: raw}
			return nil
		})
	})
	return result, err
}

func connectorLinePath(ctx context.Context, field *kiwi.Field, raw []byte) (bool, error) {
	var ids []ID
	err := visitRecord(ctx, field, raw, func(field *kiwi.Field, raw []byte) error {
		if field.Name != "guids" {
			return nil
		}
		return field.VisitRecords(ctx, raw, func(def *kiwi.Definition, raw []byte) error {
			id, err := readGUID(ctx, def, raw)
			ids = append(ids, id)
			return err
		})
	})
	return len(ids) == 1 && ids[0] == (ID{Session: 40_000_000, Local: 0}), err
}

func connectorStroke(ctx context.Context, slot connectorSlot, weight float32) (float32, bool, error) {
	if slot.raw == nil {
		return weight, false, nil
	}
	var hasStroke bool
	err := slot.def.Visit(ctx, slot.raw, func(field *kiwi.Field, raw []byte) error {
		switch field.Name {
		case "strokeWeight":
			var err error
			weight, err = readScalar[float32](ctx, field, raw)
			return err
		case "strokePaints":
			return field.VisitRecords(ctx, raw, func(_ *kiwi.Definition, _ []byte) error {
				hasStroke = true
				return nil
			})
		}
		return nil
	})
	return weight, hasStroke, err
}

func (d *Document) liveConnectorRoute(ctx context.Context, node *Node, source liveConnectorSource) (connectorRoute, error) {
	var ends [2]connectorRouteEnd
	for i, endpoint := range source.ends {
		end, err := d.liveConnectorRouteEnd(ctx, node, source.line, endpoint)
		if err != nil {
			return connectorRoute{}, fmt.Errorf("端点 %d: %w", i+1, err)
		}
		if end == nil {
			point, err := d.savedConnectorEnd(ctx, node, source.derived, i)
			if err != nil {
				return connectorRoute{}, err
			}
			if point == nil {
				return connectorRoute{}, fmt.Errorf("目标 %s 不存在或已离开页面，且无保存的线条端点", endpoint.target)
			}
			end = &connectorRouteEnd{point: *point, magnet: "NONE"}
		}
		ends[i] = *end
	}
	return routeLiveConnector(source, ends)
}

func (d *Document) liveConnectorRouteEnd(ctx context.Context, node *Node, line string, endpoint liveConnectorEndpoint) (*connectorRouteEnd, error) {
	end := &connectorRouteEnd{point: endpoint.position, magnet: endpoint.magnet}
	if !endpoint.bound {
		return end, nil
	}
	target := d.nodeRef(endpoint.target)
	if target == nil || d.connectorPage(target.ID) != d.connectorPage(node.Parent) {
		return nil, nil
	}
	if target.Kind == "CONNECTOR" || target.Kind == "DOCUMENT" || target.Kind == "CANVAS" {
		return nil, fmt.Errorf("不支持附着到 %s", target.Kind)
	}
	matrix, ok := d.connectorParentTransform(target.ID, node.Parent)
	if !ok {
		return nil, errors.New("连接线与目标之间的坐标变换无效")
	}
	if endpoint.magnet == "NONE" || endpoint.magnet == "ABSOLUTE" {
		end.point = connectorMapPoint(matrix, endpoint.position)
		return end, nil
	}
	if !target.HasSize || !finite(target.Width) || !finite(target.Height) || target.Width < 0 || target.Height < 0 {
		return nil, fmt.Errorf("连接目标 %s 缺少有效尺寸", target.ID)
	}
	width, height := float64(target.Width), float64(target.Height)
	if endpoint.magnet == "CENTER" && line != "STRAIGHT" {
		end.point = connectorMapPoint(matrix, VectorPoint{X: width / 2, Y: height / 2})
		return end, nil
	}
	origin := connectorMapPoint(matrix, VectorPoint{})
	topRight := connectorMapPoint(matrix, VectorPoint{X: width})
	bottomLeft := connectorMapPoint(matrix, VectorPoint{Y: height})
	bottomRight := connectorMapPoint(matrix, VectorPoint{X: width, Y: height})
	end.box = new(connectorBoxFromPoints(origin, topRight, bottomLeft, bottomRight))
	if target.Kind == "SHAPE_WITH_TEXT" {
		var slot connectorSlot
		err := d.VisitFields(ctx, target.ID, func(field *kiwi.Field, raw []byte) error {
			if field.Name != "nodeGenerationData" {
				return nil
			}
			var err error
			slot, err = readConnectorLineSlot(ctx, field, raw)
			return err
		})
		if err != nil {
			return nil, err
		}
		weight, hasStroke, err := connectorStroke(ctx, slot, target.StrokeWeight)
		if err != nil {
			return nil, err
		}
		if !finite(weight) || weight < 0 {
			return nil, errors.New("连接目标的描边粗细无效")
		}
		if hasStroke {
			end.outline = float64(weight) / 2
		}
	}
	return end, nil
}

// 从两条父链的公共祖先出发，避免把页面平移加上再减掉造成精度损失。
func (d *Document) connectorParentTransform(from, to ID) ([6]float32, bool) {
	identity := [6]float32{1, 0, 0, 0, 1, 0}
	common := map[ID][6]float32{}
	matrix := identity
	for node := d.nodeRef(from); node != nil; node = d.nodeRef(node.Parent) {
		common[node.ID] = matrix
		if !node.HasParent {
			break
		}
		matrix = multiplyTransform(node.Transform, matrix)
	}
	matrix = identity
	for node := d.nodeRef(to); node != nil; node = d.nodeRef(node.Parent) {
		if other, ok := common[node.ID]; ok {
			inverse, ok := inverseTransform(matrix)
			result := multiplyTransform(inverse, other)
			return result, ok && slices.IndexFunc(result[:], func(x float32) bool { return !finite(x) }) == -1
		}
		if !node.HasParent {
			break
		}
		matrix = multiplyTransform(node.Transform, matrix)
	}
	return [6]float32{}, false
}

func (d *Document) connectorPage(id ID) ID {
	for node := d.nodeRef(id); node != nil; node = d.nodeRef(node.Parent) {
		if node.Kind == "CANVAS" {
			return node.ID
		}
		if !node.HasParent {
			break
		}
	}
	return ID{}
}

func (d *Document) savedConnectorEnd(ctx context.Context, node *Node, slot connectorSlot, index int) (*VectorPoint, error) {
	if slot.raw == nil {
		return nil, nil
	}
	var size Node
	var path []byte
	matrix := [6]float32{1, 0, 0, 0, 1, 0}
	err := slot.def.Visit(ctx, slot.raw, func(field *kiwi.Field, raw []byte) error {
		switch field.Name {
		case "size":
			return readSize(ctx, &size, field, raw)
		case "transform":
			var err error
			matrix, err = readMatrix(ctx, field, raw)
			return err
		case "vectorData":
			path = raw
		}
		return nil
	})
	if err != nil || path == nil {
		return nil, err
	}
	network, err := d.readVectorData(ctx, slot.def.Field("vectorData"), path,
		VectorPoint{X: float64(size.Width), Y: float64(size.Height)}, false)
	if err != nil || network == nil || len(network.Vertices) == 0 {
		return nil, err
	}
	vertex := network.Vertices[0]
	if index == 1 {
		vertex = network.Vertices[len(network.Vertices)-1]
	}
	return new(connectorMapPoint(multiplyTransform(node.Transform, matrix), vertex.VectorPoint)), nil
}

func connectorMapPoint(matrix [6]float32, p VectorPoint) VectorPoint {
	offset := connectorMapTangent(matrix, p)
	return VectorPoint{X: offset.X + float64(matrix[2]), Y: offset.Y + float64(matrix[5])}
}

func connectorMapTangent(matrix [6]float32, p VectorPoint) VectorPoint {
	return VectorPoint{
		X: float64(matrix[0])*p.X + float64(matrix[1])*p.Y,
		Y: float64(matrix[3])*p.X + float64(matrix[4])*p.Y,
	}
}
