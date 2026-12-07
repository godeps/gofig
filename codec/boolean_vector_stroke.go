// 布尔操作数描边语义与 design/packages/core/src/canvas/boolean.ts 对齐。
// Copyright (c) 2026 Danila Poyarkov and OpenPencil contributors，MIT 许可见 design/LICENSE。
package codec

import (
	"context"
	"fmt"
	"slices"

	"github.com/godeps/gofig/render"
)

// strokedVectorOperand 分别保留矢量网络的中心线与填充区域。
// 独立开放边始终居中描边，闭合区域按归档的填充轮廓裁切。
func (r *booleanResolver) strokedVectorOperand(ctx context.Context, n *Node, filled bool) (render.PathOperand, error) {
	network, err := r.doc.VectorNetwork(ctx, n.ID)
	if err != nil {
		return render.PathOperand{}, err
	}
	saved, _, err := r.doc.savedGeometry(ctx, n.ID, false, true)
	if err != nil {
		return render.PathOperand{}, err
	}
	var outlines []GeometryPath
	if network != nil {
		outlines, err = network.OutlinePaths(ctx, n.Radius)
		if err != nil {
			return render.PathOperand{}, err
		}
	}
	if len(outlines) == 0 {
		outlines = saved
	}
	if len(outlines) == 0 {
		return render.PathOperand{}, fmt.Errorf("矢量操作数没有可用于描边的轮廓")
	}
	// CanvasKit 先连接网络路径再计算描边，保留内轮廓和共用边。
	joined := func(parts []GeometryPath) (render.PathOperand, error) {
		path := render.PathOperand{Shape: render.Path, Matrix: identityPathMatrix, EvenOdd: len(parts) > 0}
		for _, p := range parts {
			path.EvenOdd = path.EvenOdd && p.WindingRule == "EVENODD"
			if len(path.Data)+len(p.Commands) > 16<<20 {
				return render.PathOperand{}, fmt.Errorf("布尔矢量轮廓过大")
			}
			path.Data = append(path.Data, p.Commands...)
		}
		return path, nil
	}
	outline, err := joined(outlines)
	if err != nil {
		return render.PathOperand{}, err
	}
	fill := outline
	if len(saved) != 0 || network != nil && len(network.Regions) > 1 {
		if len(saved) == 0 {
			saved = outlines
		}
		// 区域样式 ID 决定矢量单独绘制的颜色；布尔运算只取区域覆盖范围。
		for i := range saved {
			saved[i].Style = 0
		}
		fill, err = unionGeometry(ctx, saved)
		if err != nil {
			return render.PathOperand{}, err
		}
	}
	var pieces []render.PathOperand
	if filled {
		pieces = append(pieces, fill)
	}
	align := n.StrokeAlign
	if network != nil && len(network.Regions) == 0 && network.hasOpenEdges() {
		align = "CENTER"
	}
	stroke := outline
	if align != "CENTER" && align != "" {
		// 部分矢量在区域路径之后还保存开放边，其描边始终居中。
		if network != nil && len(network.Regions) > 0 && len(outlines) > len(network.Regions) {
			rcount := len(network.Regions)
			stroke, err = joined(outlines[:rcount])
			if err != nil {
				return render.PathOperand{}, err
			}
			tail, err := joined(outlines[rcount:])
			if err != nil {
				return render.PathOperand{}, err
			}
			tail.StrokeWidth, tail.StrokeAlign = n.StrokeWeight, "CENTER"
			pieces = append(pieces, tail)
		}
		op := render.PathIntersect
		if align == "OUTSIDE" {
			op = render.PathSubtract
		} else if align != "INSIDE" {
			return render.PathOperand{}, fmt.Errorf("无效的布尔描边对齐 %q", align)
		}
		stroke.StrokeWidth, stroke.StrokeAlign = 2*n.StrokeWeight, "CENTER"
		band, err := render.CombinePaths(ctx, op, []render.PathOperand{stroke, fill})
		if err != nil {
			return render.PathOperand{}, err
		}
		stroke = resultOperand(band)
	} else {
		stroke.StrokeWidth, stroke.StrokeAlign = n.StrokeWeight, "CENTER"
	}
	pieces = append(pieces, stroke)
	if len(pieces) == 1 {
		return pieces[0], nil
	}
	united, err := render.CombinePaths(ctx, render.PathUnion, pieces)
	return resultOperand(united), err
}

// 单选操作数时，按图层的端点、连接与虚线样式重建独立描边。
func operandVectorStrokeOutlines(ctx context.Context, node Node, network *VectorNetwork, style StrokeShape) ([]GeometryPath, error) {
	if node.Radius != 0 || node.HasCustomCorners() || slices.ContainsFunc(network.Vertices, func(v VectorVertex) bool {
		return v.CornerRadius != nil || v.StrokeCap != "" || v.StrokeJoin != ""
	}) {
		return nil, fmt.Errorf("矢量操作数含独立顶点圆角、端点或转角")
	}
	if style.MiterLimit != nil && *style.MiterLimit != 4 {
		return nil, fmt.Errorf("矢量操作数带自定义尖角限制")
	}
	regions, err := createdRegionPaths(ctx, network)
	if err != nil {
		return nil, err
	}
	return createdStrokeOutlines(ctx, network, regions, LayerStroke{Weight: node.StrokeWeight,
		Align: node.StrokeAlign, Join: node.StrokeJoin, Cap: style.Cap, Dashes: style.Dashes})
}
