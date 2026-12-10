package codec

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/godeps/gofig/codec/kiwi"
)

// EditWithConnectorRouting 提交编辑，并更新受影响的既存连接线路由和缓存。canEdit
// 限制可以重写的既存连接线，nil 表示整个文档。调用方仍须检查其直接编辑。
func (d *Document) EditWithConnectorRouting(ctx context.Context, canEdit func(ID) bool, apply func(*Document) error) error {
	if d.routingConnectors {
		return d.Edit(apply)
	}
	return d.Edit(func(draft *Document) error {
		draft.routingConnectors = true
		if err := apply(draft); err != nil {
			return err
		}
		if err := draft.updateLiveConnectors(ctx, d, canEdit); err != nil {
			return err
		}
		draft.routingConnectors = false
		return nil
	})
}

func (d *Document) updateLiveConnectors(ctx context.Context, before *Document, canEdit func(ID) bool) error {
	for _, id := range d.connectorIDs {
		if err := ctx.Err(); err != nil {
			return err
		}
		previous, current := before.nodeRef(id), d.nodeRef(id)
		if previous == nil {
			continue
		}
		affected, err := d.connectorInputsChanged(ctx, before, previous, current)
		if err == nil && affected {
			err = d.updateLiveConnector(ctx, before, previous, current, canEdit)
		}
		if err != nil {
			return fmt.Errorf("FIG 连接线 %s: %w", id, err)
		}
	}
	return nil
}

func (d *Document) connectorInputsChanged(ctx context.Context, before *Document, previous, current *Node) (bool, error) {
	if previous.Parent != current.Parent || previous.Transform != current.Transform ||
		previous.Width != current.Width || previous.Height != current.Height {
		return true, nil
	}
	if !bytes.Equal(before.records[previous.recordIndex], d.records[current.recordIndex]) {
		old, err := before.connectorInputFields(ctx, previous.ID)
		if err != nil {
			return false, err
		}
		now, err := d.connectorInputFields(ctx, current.ID)
		if err != nil {
			return false, err
		}
		if len(old) != len(now) {
			return true, nil
		}
		for name, raw := range old {
			if !bytes.Equal(raw, now[name]) {
				return true, nil
			}
		}
	}
	oldPage, newPage := before.connectorPage(previous.Parent), d.connectorPage(current.Parent)
	err := d.VisitFields(ctx, current.ID, func(field *kiwi.Field, raw []byte) error {
		if field.Name != "connectorStart" && field.Name != "connectorEnd" {
			return nil
		}
		return visitRecord(ctx, field, raw, func(field *kiwi.Field, raw []byte) error {
			if field.Name != "endpointNodeID" {
				return nil
			}
			id, err := readID(ctx, field, raw)
			if err != nil || id == unsetConnectorTarget {
				return err
			}
			old, now := before.nodeRef(id), d.nodeRef(id)
			oldAttached := old != nil && before.connectorPage(id) == oldPage
			attached := now != nil && d.connectorPage(id) == newPage
			if oldAttached != attached {
				return errConnectorInputsChanged
			}
			if !attached {
				return nil
			}
			if old.HasSize != now.HasSize || old.Width != now.Width || old.Height != now.Height ||
				now.Kind == "SHAPE_WITH_TEXT" && !bytes.Equal(before.records[old.recordIndex], d.records[now.recordIndex]) {
				return errConnectorInputsChanged
			}
			a, aOK := before.connectorParentTransform(id, previous.Parent)
			b, bOK := d.connectorParentTransform(id, current.Parent)
			if a != b || aOK != bOK {
				return errConnectorInputsChanged
			}
			return nil
		})
	})
	if errors.Is(err, errConnectorInputsChanged) {
		return true, nil
	}
	return false, err
}

var errConnectorInputsChanged = errors.New("连接线路由输入已变化")

func (d *Document) connectorInputFields(ctx context.Context, id ID) (map[string][]byte, error) {
	fields := map[string][]byte{}
	err := d.VisitFields(ctx, id, func(field *kiwi.Field, raw []byte) error {
		switch field.Name {
		case "connectorStart", "connectorEnd", "connectorLineStyle", "connectorStartCap", "connectorEndCap",
			"connectorControlPoints", "connectorBezierControlPoints", "connectorTextMidpoint",
			"connectorType", "connectorVersion", "nodeGenerationData", "derivedImmutableFrameData":
			fields[field.Name] = raw
		}
		return nil
	})
	return fields, err
}

func (d *Document) updateLiveConnector(ctx context.Context, before *Document, previous, current *Node, canEdit func(ID) bool) error {
	source, err := d.readLiveConnector(ctx, current.ID)
	if err != nil {
		return err
	}
	updates := map[string]any{}
	oldSource, err := before.readLiveConnector(ctx, previous.ID)
	if err != nil {
		return err
	}
	oldRoute, err := before.liveConnectorRoute(ctx, previous, oldSource)
	if err != nil {
		return err
	}
	inputsChanged := oldSource.line != source.line || oldSource.caps != source.caps || oldSource.weight != source.weight ||
		oldSource.ends != source.ends || !slices.Equal(oldSource.elbow, source.elbow) || !slices.Equal(oldSource.bezier, source.bezier)
	for i, end := range source.ends {
		if !end.bound || d.nodeRef(end.target) != nil && d.connectorPage(end.target) == d.connectorPage(current.Parent) {
			continue
		}
		if oldSource.ends[i].target != end.target || !oldSource.ends[i].bound {
			return fmt.Errorf("连接目标 %s 不在当前页面", end.target)
		}
		// 只解除失去目标的一端，保留迁移或删除前最后绘制的位置。
		index := 0
		if i == 1 {
			index = len(oldRoute.points) - 1
		}
		point := oldRoute.points[index]
		if previous.Parent != current.Parent {
			matrix, ok := d.connectorParentTransform(previous.Parent, current.Parent)
			if !ok {
				return errors.New("无法将原端点转换到新父层")
			}
			point = connectorMapPoint(matrix, point)
		}
		if !validConnectorPoint(point) {
			return errors.New("解除连接后的端点超出有效范围")
		}
		source.ends[i] = liveConnectorEndpoint{magnet: "NONE", position: VectorPoint{
			X: float64(float32(point.X)), Y: float64(float32(point.Y)),
		}}
		updates[connectorEndFields[i]] = encodeConnectorEndpoint(source.ends[i])
	}
	route, err := d.liveConnectorRoute(ctx, current, source)
	if err != nil {
		return err
	}
	if len(updates) == 0 && !inputsChanged && previous.Parent == current.Parent &&
		previous.Transform == current.Transform && previous.Width == current.Width && previous.Height == current.Height &&
		sameConnectorRoute(oldRoute, route) {
		return nil
	}
	if canEdit != nil && !canEdit(current.ID) {
		return errors.New("Rerouting would change a connector outside the selected layers.")
	}
	return d.saveLiveConnectorRoute(ctx, current, route, updates)
}

var connectorEndFields = [2]string{"connectorStart", "connectorEnd"}

func encodeConnectorEndpoint(endpoint liveConnectorEndpoint) map[string]any {
	target := unsetConnectorTarget
	if endpoint.bound {
		target = endpoint.target
	}
	return map[string]any{
		"endpointNodeID": encodeID(target), "magnet": endpoint.magnet,
		"position": map[string]any{"x": float32(endpoint.position.X), "y": float32(endpoint.position.Y)},
	}
}

func (d *Document) saveLiveConnectorRoute(ctx context.Context, current *Node, route connectorRoute, updates map[string]any) error {
	// 线条和标签子层的位置都依赖旧路径。保留生成源字段，让读者重建这些缓存。
	raw := d.records[current.recordIndex]
	for _, name := range [...]string{"derivedImmutableFrameData", "derivedImmutableFrameDataVersion"} {
		if d.node.Field(name) == nil {
			continue
		}
		field, err := lookupField(ctx, d.node, raw, name)
		if err != nil {
			return err
		}
		if field != nil {
			updates[name] = nil
		}
	}
	transform := current.Transform
	bounds := route.bounds()
	if transform[0] == 1 && transform[1] == 0 && transform[3] == 0 && transform[4] == 1 {
		transform[2], transform[5] = bounds.X, bounds.Y
	} else {
		inverse, ok := inverseTransform(transform)
		if !ok {
			return errors.New("连接线局部坐标变换不可逆")
		}
		for i, p := range route.points {
			route.points[i] = connectorMapPoint(inverse, p)
		}
		for i, tangent := range route.tangents {
			route.tangents[i] = connectorMapTangent(inverse, tangent)
		}
		bounds = route.bounds()
		origin := connectorMapPoint(transform, VectorPoint{X: float64(bounds.X), Y: float64(bounds.Y)})
		transform[2], transform[5] = float32(origin.X), float32(origin.Y)
	}
	if !validBounds(bounds) || !finite(transform[2]) || !finite(transform[5]) {
		return errors.New("连接线路径包围盒无效")
	}
	updates["transform"] = encodeMatrix(transform)
	updates["size"] = map[string]any{"x": bounds.Width, "y": bounds.Height}
	current = d.mutableNode(current.ID)
	if err := d.patchFields(ctx, current, updates); err != nil {
		return err
	}
	current.Transform = transform
	current.Width, current.Height, current.HasSize = bounds.Width, bounds.Height, true
	return nil
}

// FIG 自由端点和手动控制点使用父层坐标，保持世界位置的移动也须转换这些字段。
func (d *Document) rebaseConnectorControls(ctx context.Context, node *Node, parent ID, updates map[string]any) error {
	matrix, ok := d.connectorParentTransform(node.Parent, parent)
	if !ok {
		return errors.New("无法转换连接线的父层坐标")
	}
	source, err := d.readLiveConnector(ctx, node.ID)
	if err != nil {
		return err
	}
	for i, end := range source.ends {
		if !end.bound {
			end.position = connectorMapPoint(matrix, end.position)
			if !validConnectorPoint(end.position) {
				return errors.New("移动后的连接线端点超出有效范围")
			}
			updates[connectorEndFields[i]] = encodeConnectorEndpoint(end)
		}
	}
	for _, item := range []struct {
		field  string
		points []connectorControl
		elbow  bool
	}{
		{"connectorControlPoints", source.elbow, true},
		{"connectorBezierControlPoints", source.bezier, false},
	} {
		if len(item.points) == 0 {
			continue
		}
		points := make([]any, 0, len(item.points))
		for _, control := range item.points {
			p := connectorMapPoint(matrix, control.point)
			x, y := float32(1), float32(0)
			if item.elbow {
				direction := VectorPoint{Y: 1}
				if control.horizontal {
					direction = VectorPoint{X: 1}
				}
				axis := connectorMapTangent(matrix, direction)
				if axis.X != 0 && axis.Y != 0 {
					return errors.New("斜向变换无法保留正交连接线的手动控制线")
				}
				if axis.X == 0 {
					x, y = 0, 1
				}
			}
			if !validConnectorPoint(p) {
				return errors.New("移动后的连接线控制点超出有效范围")
			}
			points = append(points, map[string]any{
				"position": map[string]any{"x": float32(p.X), "y": float32(p.Y)},
				"axis":     map[string]any{"x": x, "y": y},
			})
		}
		updates[item.field] = points
	}
	return nil
}
