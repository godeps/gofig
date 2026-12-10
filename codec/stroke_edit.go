package codec

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
)

// StrokeChange 指定要修改的描边参数。边宽依次是上、右、下、左，空的虚线数组清除间隔。
type StrokeChange struct {
	Color       *Color
	Weight      *float32
	Align       *string
	Cap         *string
	Join        *string
	DashPattern *[]float32
	SideWeights *[4]float32
	Independent *bool
}

// SetStroke 原子修改明确指定的颜色和几何。几何有变化时，用可重建的源参数替换失效的轮廓。
func (d *Document) SetStroke(ctx context.Context, id ID, change StrokeChange) error {
	node := d.mutableNode(id)
	if node == nil {
		return errors.New("FIG 描边图层不存在")
	}
	updated := *node
	values := make(map[string]any)
	if change.Weight != nil {
		if !strokeLength(*change.Weight) {
			return errors.New("FIG 描边宽度无效")
		}
		updated.StrokeWeight = *change.Weight
		if updated.StrokeWeight != node.StrokeWeight {
			values["strokeWeight"] = updated.StrokeWeight
		}
	}
	if change.Align != nil {
		if *change.Align != "INSIDE" && *change.Align != "CENTER" && *change.Align != "OUTSIDE" {
			return errors.New("FIG 描边对齐无效")
		}
		updated.StrokeAlign = *change.Align
		if updated.StrokeAlign != node.StrokeAlign {
			values["strokeAlign"] = updated.StrokeAlign
		}
	}
	if change.Join != nil {
		if *change.Join != "MITER" && *change.Join != "ROUND" && *change.Join != "BEVEL" {
			return errors.New("FIG 描边连接无效")
		}
		updated.StrokeJoin = *change.Join
		if updated.StrokeJoin != node.StrokeJoin {
			values["strokeJoin"] = updated.StrokeJoin
		}
	}
	raw := d.records[node.recordIndex]
	setIfChanged := func(key string, value any) error {
		field := d.node.Field(key)
		if field == nil {
			return fmt.Errorf("文件 schema 不支持修改字段 %q", key)
		}
		before, err := lookupField(ctx, d.node, raw, key)
		if err != nil {
			return err
		}
		after, err := field.EncodeValue(ctx, value)
		if err != nil {
			return err
		}
		if !bytes.Equal(before, after) {
			values[key] = value
		}
		return nil
	}
	if change.Cap != nil {
		if !supportsStrokeCap(*change.Cap) || *change.Cap == "" {
			return errors.New("FIG 描边端点无效")
		}
		if err := setIfChanged("strokeCap", *change.Cap); err != nil {
			return err
		}
	}
	if change.DashPattern != nil {
		if _, err := normalizeDashPattern(*change.DashPattern); err != nil {
			return err
		}
		pattern := make([]any, len(*change.DashPattern))
		for i, interval := range *change.DashPattern {
			pattern[i] = interval
		}
		if err := setIfChanged("dashPattern", pattern); err != nil {
			return err
		}
	}
	if change.Independent != nil {
		updated.IndependentStrokeWeights = *change.Independent
	}
	if change.SideWeights != nil {
		if change.Independent != nil && !*change.Independent {
			return errors.New("设置独立边宽时必须启用独立边宽")
		}
		updated.IndependentStrokeWeights = true
		for i, weight := range *change.SideWeights {
			if !strokeLength(weight) {
				return errors.New("FIG 独立边框宽度无效")
			}
			if err := setIfChanged(strokeSideFields[i], weight); err != nil {
				return err
			}
		}
	}
	if updated.IndependentStrokeWeights != node.IndependentStrokeWeights {
		values["borderStrokeWeightsIndependent"] = updated.IndependentStrokeWeights
	}
	geometryChanged := len(values) != 0
	if change.Color != nil {
		if !validColor(*change.Color) {
			return errors.New("FIG 描边颜色无效")
		}
		values["strokePaints"] = []any{literalSolidPaint(*change.Color)}
		if d.node.Field(strokeFields.reference) != nil {
			values[strokeFields.reference] = nil
		}
	}
	var fields []string
	if change.Weight != nil {
		fields = append(fields, "STROKE_WEIGHT")
	}
	if change.SideWeights != nil {
		fields = append(fields, strokeSideVariableFields[:]...)
	}
	unbound, err := d.unbindProperties(ctx, node, fields...)
	if err != nil {
		return err
	}
	if len(values) == 0 && len(unbound) == 0 {
		return nil
	}
	if geometryChanged {
		outlines, err := d.Geometry(ctx, id, true)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(outlines, func(path GeometryPath) bool { return path.Style != 0 }) {
			return errors.New("无法重建含独立区域样式的 FIG 描边")
		}
		if d.node.Field("strokeGeometry") != nil {
			values["strokeGeometry"] = nil
		}
	}
	patched, err := d.encodePatch(ctx, node, values, unbound)
	if err != nil {
		return err
	}
	parent := d.nodeRef(node.Parent)
	generatedLine := node.Kind == "VECTOR" && parent != nil && parent.Kind == "CONNECTOR"
	if geometryChanged && !generatedLine {
		// 连接线的投影含标签断口和端帽。源模板会重建这些分段的轮廓。
		source := OccurrenceOutline{Source: id, Scale: [2]float64{1, 1}}
		if _, err := d.strokeShapeFor(ctx, updated, source, source, ID{}, patched, false, 1, 1, InstanceEdit{}); err != nil {
			return fmt.Errorf("无法重建修改后的 FIG 描边: %w", err)
		}
	}
	// 布尔层自身的描边不参与其结果路径，也不参与外层布尔操作数；它始终沿
	// 当前结果实时绘制。只有普通操作数的描边变化需要使布尔祖先失效。
	affectsBoolean := node.Internal && node.Kind != "BOOLEAN_OPERATION"
	if node.Kind != "BOOLEAN_OPERATION" && d.IsBooleanOperand(id) {
		before, err := NewStyleResolver(d).Paints(ctx, id, true)
		affectsBoolean = affectsBoolean || err != nil || geometryChanged || len(unbound) != 0 || !slices.ContainsFunc(before, drawsPathPaint)
	}
	var booleanRoots []*Node
	if affectsBoolean {
		booleanRoots = d.booleanPaintRoots(ctx, node, true)
		if err := d.checkPlacedBooleanEdits(ctx, booleanRoots...); err != nil {
			return err
		}
	}
	d.records[node.recordIndex], d.edited = patched, true
	*node = updated
	for _, root := range booleanRoots {
		d.invalidateBooleansFrom(root)
	}
	return nil
}
