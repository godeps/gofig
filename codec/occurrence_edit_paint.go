package codec

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
)

// SetOccurrenceLinearFill 写入放置专属的双锚点线性渐变。
func (d *Document) SetOccurrenceLinearFill(ctx context.Context, path string, first, last Color, direction string) error {
	owner, relative, err := parseOccurrenceEditPath(path)
	if err != nil {
		return err
	}
	gradient, err := linearFillGradient(first, last, direction)
	if err != nil {
		return err
	}
	target, err := d.occurrenceAppearanceTarget(ctx, owner, path)
	if err != nil {
		return err
	}
	if !supportsOccurrenceSolidFill(target.Layer) {
		return errors.New("该实例子层的填充需要额外保真编辑能力")
	}
	patch := occurrenceContentPatch{paints: map[string][]any{"fillPaints": {encodeLinearFill(gradient)}}}
	return d.commitOccurrenceContent(ctx, owner, relative, patch, func() error {
		target, err := d.occurrenceAppearanceTarget(ctx, owner, path)
		if err != nil {
			return err
		}
		paints, err := NewStyleResolver(d).OccurrencePaints(ctx, target, false)
		if err != nil {
			return err
		}
		if len(paints) != 1 || paints[0].Kind != "GRADIENT_LINEAR" || paints[0].Gradient == nil {
			return errors.New("实例子层渐变覆盖未生效")
		}
		effective := paints[0].Gradient
		if effective.Transform != gradient.Transform || !slices.Equal(effective.Stops, gradient.Stops) {
			return errors.New("实例子层渐变方向或锚点覆盖未生效")
		}
		return d.checkOccurrencePresentation(ctx, target)
	})
}

// SetOccurrenceStroke 将描边颜色、宽度和对齐写入路径所属的放置。
func (d *Document) SetOccurrenceStroke(ctx context.Context, path string, change StrokeChange) (Node, error) {
	owner, relative, err := parseOccurrenceEditPath(path)
	if err != nil {
		return Node{}, err
	}
	target, err := d.occurrenceAppearanceTarget(ctx, owner, path)
	if err != nil {
		return Node{}, err
	}
	if target.Layer.Kind == "TEXT" || target.Layer.Kind == "TEXT_PATH" {
		return Node{}, errors.New("实例文字描边需要额外渲染能力")
	}
	resolver := NewStyleResolver(d)
	paints, err := resolver.OccurrencePaints(ctx, target, true)
	if err != nil {
		return Node{}, err
	}
	if len(paints) == 0 && change.Color == nil {
		return Node{}, errors.New("新增实例描边需要颜色")
	}
	patch, err := d.occurrenceStrokePatch(ctx, owner, target, change)
	if err != nil {
		return Node{}, err
	}
	if len(patch.fields) == 0 && len(patch.paints) == 0 {
		return target.Layer, nil
	}
	var projected Node
	err = d.commitOccurrenceContent(ctx, owner, relative, patch, func() error {
		target, err := d.occurrenceAppearanceTarget(ctx, owner, path)
		if err != nil {
			return err
		}
		projected = target.Layer
		if change.Weight != nil && !sameOccurrenceLength(projected.StrokeWeight, *change.Weight) ||
			change.Align != nil && projected.StrokeAlign != *change.Align {
			return errors.New("实例子层描边几何覆盖未生效")
		}
		if change.Color != nil {
			paints, err := resolver.OccurrencePaints(ctx, target, true)
			if err != nil {
				return err
			}
			if len(paints) != 1 || paints[0].Bound || paints[0].Color != *change.Color {
				return errors.New("实例子层描边颜色覆盖未生效")
			}
		}
		if _, err := d.OccurrenceStrokeShape(ctx, target); err != nil {
			return err
		}
		return d.checkOccurrencePresentation(ctx, target)
	})
	return projected, err
}

func (d *Document) occurrenceStrokePatch(
	ctx context.Context, owner ID, target InstanceOccurrence, change StrokeChange,
) (occurrenceContentPatch, error) {
	patch := occurrenceContentPatch{fields: make(map[string]any)}
	if change.Cap != nil || change.Join != nil || change.DashPattern != nil || change.SideWeights != nil || change.Independent != nil {
		return patch, errors.New("实例子层描边只支持颜色、宽度和对齐")
	}
	if change.Color != nil {
		if !validColor(*change.Color) {
			return patch, errors.New("实例子层描边颜色无效")
		}
		patch.paints = map[string][]any{"strokePaints": {literalSolidPaint(*change.Color)}}
	}
	if change.Weight != nil {
		if !strokeLength(*change.Weight) {
			return patch, errors.New("实例子层描边宽度无效")
		}
		geometry, err := d.InstanceGeometry(ctx, owner)
		if err != nil {
			return patch, err
		}
		patch.fields["strokeWeight"] = *change.Weight / geometry.Scale
		patch.unbind = append(patch.unbind, "STROKE_WEIGHT")
	}
	if change.Align != nil {
		if !slices.Contains([]string{"INSIDE", "CENTER", "OUTSIDE"}, *change.Align) {
			return patch, errors.New("实例子层描边对齐无效")
		}
		patch.fields["strokeAlign"] = *change.Align
	}
	if len(patch.fields) != 0 {
		_, err := d.OccurrenceStrokeShape(ctx, target)
		if err != nil {
			return patch, err
		}
		paths := target.StrokeOutline.Paths
		if paths == nil {
			paths, err = d.Geometry(ctx, target.StrokeOutline.Source, true)
			if err != nil {
				return patch, err
			}
		}
		if slices.ContainsFunc(paths, func(path GeometryPath) bool { return path.Style != 0 }) {
			return patch, errors.New("无法重建含独立区域样式的实例描边")
		}
		patch.clearDerived = []string{"strokeGeometry", "strokeWeight"}
	}
	return patch, nil
}

func sameOccurrenceLength(a, b float32) bool {
	return math.Abs(float64(a-b)) <= float64(max(1, b))*1e-6
}

func parseOccurrenceEditPath(path string) (ID, string, error) {
	owner, relative, child := strings.Cut(path, "/")
	id, err := ParseID(owner)
	if err != nil || !child || relative == "" || len(path) > 8192 {
		return ID{}, "", errors.New("实例子层路径无效")
	}
	return id, relative, nil
}
