package codec

import (
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/godeps/gofig/codec/kiwi"
)

// CurvedTextDrawing keeps the pen locations, rotations and form of an author's
// path text. Color bindings may vary without requiring another shape operation.
func (r *StyleResolver) CurvedTextDrawing(ctx context.Context, node Node) ([]TextOutline, []Paint, error) {
	if node.Kind != "TEXT_PATH" {
		return nil, nil, fmt.Errorf("图层 %s 不是路径文字", node.ID)
	}
	d := r.document
	network, err := d.TextPathNetwork(ctx, node.ID)
	if err != nil {
		return nil, nil, err
	}
	if network == nil || network.SourceSize.X <= 0 || network.SourceSize.Y <= 0 || len(network.Segments) == 0 {
		return nil, nil, fmt.Errorf("路径文字需要按当前尺寸重新排版")
	}
	source, derived, err := d.TextData(ctx, node.ID)
	if err != nil {
		return nil, nil, err
	}
	if source["characters"] != node.Text || HasTextRuns(source) || node.TextFormat.Decoration != "NONE" {
		return nil, nil, fmt.Errorf("路径文字需要分段或装饰绘制")
	}
	glyphs, rects, err := d.DecodePlacedTextDrawing(ctx, node.Text, derived)
	if err != nil {
		return nil, nil, err
	}
	if len(rects) != 0 || len(glyphs) == 0 || !slices.ContainsFunc(glyphs, func(g TextOutline) bool { return g.Rotation != 0 }) {
		return nil, nil, fmt.Errorf("路径文字缺少可验证的原始旋转字形")
	}
	entries, err := d.PropertyBindings(ctx, node)
	if err != nil {
		return nil, nil, err
	}
	for field, data := range entries {
		if data["dataType"] == "ALIAS" || data["dataType"] == "EXPRESSION" || data["dataType"] == "FONT_STYLE" {
			switch field {
			case "FONT_FAMILY", "FONT_STYLE", "FONT_SIZE", "TEXT_DATA", "LINE_HEIGHT", "LETTER_SPACING", "WIDTH", "HEIGHT":
				return nil, nil, fmt.Errorf("路径文字的 %s 绑定需要重排", field)
			}
		}
	}
	fills, err := r.Paints(ctx, node.ID, false)
	if err != nil {
		return nil, nil, err
	}
	strokes, err := r.Paints(ctx, node.ID, true)
	if err != nil {
		return nil, nil, err
	}
	fills = slices.Clone(fills)
	for i, p := range fills {
		if p.Visible && p.Bound {
			v, err := r.Variables(ctx, nil)
			if err != nil {
				return nil, nil, err
			}
			scope, err := v.Scope(ctx, node.ID)
			if err != nil {
				return nil, nil, err
			}
			fills[i], _, err = scope.ResolvePaintColor(p)
			if err != nil {
				return nil, nil, err
			}
		}
	}
	view := node
	view.Kind = "TEXT"
	if slices.ContainsFunc(strokes, func(p Paint) bool { return p.Visible && p.Opacity > 0 }) && node.HasStrokeWidth() {
		paths, err := d.Geometry(ctx, node.ID, true)
		if err != nil {
			return nil, nil, err
		}
		if len(paths) == 0 {
			return nil, nil, fmt.Errorf("路径文字缺少描边轮廓")
		}
	}
	if !CanPaintSavedGlyphDrawing(view, fills, nil, nil) {
		return nil, nil, fmt.Errorf("路径文字含需要另行绘制的填充或描边")
	}
	return glyphs, fills, nil
}

// PathTextBounds 返回导入器在原路径框坐标内计算的选取框。路径网络使用独立的归一化尺寸。
func (d *Document) PathTextBounds(ctx context.Context, n Node) (Bounds, error) {
	w, h := float64(n.Width), float64(n.Height)
	bounds := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for _, stroke := range []bool{false, true} {
		paths, err := d.Geometry(ctx, n.ID, stroke)
		if err != nil {
			return Bounds{}, err
		}
		for _, p := range paths {
			box, ok, err := PathCoordinateBounds(ctx, p.Commands)
			if err != nil {
				return Bounds{}, err
			}
			if ok {
				bounds = [4]float64{min(bounds[0], box[0]), min(bounds[1], box[1]), max(bounds[2], box[2]), max(bounds[3], box[3])}
			}
		}
	}
	if math.IsInf(bounds[0], 1) {
		bounds = [4]float64{0, 0, w, h}
	}
	_, derived, err := d.TextData(ctx, n.ID)
	if err != nil {
		return Bounds{}, err
	}
	glyphs, _, err := d.DecodePlacedTextDrawing(ctx, n.Text, derived)
	if err != nil {
		return Bounds{}, err
	}
	for _, g := range glyphs {
		x, y, size := float64(g.X), float64(g.Y), float64(g.FontSize)
		bounds = [4]float64{min(bounds[0], x-size*.25), min(bounds[1], y-size), max(bounds[2], x+size), max(bounds[3], y+size*.35)}
	}
	l, t, r, b := PathTextOverflow(w, h, bounds)
	return Bounds{X: float32(-l), Y: float32(-t), Width: float32(w + l + r), Height: float32(h + t + b)}, nil
}

// PathTextOverflow 计算路径文字的四边溢出量，并为超过原框的边保留一个抗锯齿像素。
func PathTextOverflow(w, h float64, box [4]float64) (left, top, right, bottom float64) {
	outside := func(n float64) float64 {
		if n > 0 {
			return n + 1
		}
		return 0
	}
	return outside(-box[0]), outside(-box[1]), outside(box[2] - w), outside(box[3] - h)
}

// MaterializePathText 在字符或排版变更使原路径字形失效时，将当前扩展选取框转为可编辑文字框。
// 与发布的交互后端相同，保留独立存储的描边轮廓及它在页面中的位置。
func (d *Document) MaterializePathText(ctx context.Context, id ID) error {
	return d.Edit(func(draft *Document) error {
		n := draft.mutableNode(id)
		if n == nil || n.Kind != "TEXT_PATH" {
			return fmt.Errorf("图层 %s 不是路径文字", id)
		}
		box, err := draft.PathTextBounds(ctx, *n)
		if err != nil {
			return err
		}
		moved := n.Transform
		moved[2] += box.X
		moved[5] += box.Y
		extras := make(map[string][]byte)
		if box.X != 0 || box.Y != 0 {
			err = draft.VisitFields(ctx, id, func(f *kiwi.Field, raw []byte) error {
				if f.Name != "fillGeometry" && f.Name != "strokeGeometry" {
					return nil
				}
				shifted, err := draft.transformGeometryPaths(ctx, f, raw, func(data []byte) ([]byte, error) { return TranslatePath(ctx, data, -float64(box.X), -float64(box.Y)) })
				if err == nil {
					extras[f.Name] = shifted
				}
				return err
			})
			if err != nil {
				return err
			}
		}
		if err = draft.invalidateTextLayout(ctx, draft.records[n.recordIndex], extras); err != nil {
			return err
		}
		values := map[string]any{"type": "TEXT", "size": map[string]any{"x": box.Width, "y": box.Height}, "transform": encodeMatrix(moved)}
		for _, field := range []string{"vectorData", "textPathStart"} {
			if draft.node.Field(field) != nil {
				values[field] = nil
			}
		}
		patched, err := draft.encodePatch(ctx, n, values, extras)
		if err != nil {
			return err
		}
		n.Kind, n.Width, n.Height, n.Transform = "TEXT", box.Width, box.Height, moved
		draft.records[n.recordIndex], draft.edited = patched, true
		return nil
	})
}
