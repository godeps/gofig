package preview

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
	"github.com/godeps/gofig/render"
)

// Decorations can belong to a hyperlink run even when the containing layer
// has none. Split the saved glyphs by the actual style at each character.
func (b *frameBuilder) placedRunUnderlines(ctx context.Context, id codec.ID, occurrence codec.InstanceOccurrence, table map[uint32]map[string]any, styles map[uint32]codec.TextRunStyle, glyphs []codec.TextOutline, ids []uint32) ([]codec.TextDecorationRect, error) {
	var result []codec.TextDecorationRect
	for begin := 0; begin < len(ids); {
		styleID := ids[begin]
		end := begin + 1
		for end < len(ids) && ids[end] == styleID {
			end++
		}
		style := styles[styleID]
		switch style.Node.TextFormat.Decoration {
		case "", "NONE":
		case "UNDERLINE":
			skip, err := b.underlineSkipInk(ctx, id, occurrence, table[styleID])
			if err != nil {
				return nil, err
			}
			rects, err := b.rebuildSavedUnderline(ctx, glyphs[begin:end], style, skip)
			if err != nil {
				return nil, err
			}
			for i := range rects {
				rects[i].StyleID = styleID
			}
			result = append(result, rects...)
		default:
			return nil, fmt.Errorf("实例文字装饰 %q 缺少对应的原始矩形", style.Node.TextFormat.Decoration)
		}
		begin = end
	}
	return result, nil
}

// rebuildSavedUnderline follows the stored advances and baseline of each line
// when a placed style adds a solid, skip-ink underline after shaping.
func (b *frameBuilder) rebuildSavedUnderline(ctx context.Context, glyphs []codec.TextOutline, style codec.TextRunStyle, skip bool) ([]codec.TextDecorationRect, error) {
	top, thickness, ok := b.layout.renderer.UnderlineMetrics(style.Node.FontFamily, style.Weight, style.Italic)
	if !ok {
		return nil, fmt.Errorf("原始下划线缺少字体 %q 的可用度量", style.Node.FontFamily)
	}
	type line struct {
		y, left, right, size float32
		gaps                 [][2]float32
	}
	var lines []line
	for i, g := range glyphs {
		if g.Rotation != 0 || g.FontSize <= 0 {
			return nil, fmt.Errorf("原始下划线缺少水平字形")
		}
		advance := float32(0)
		if g.HasAdvance {
			advance = g.Advance
		} else if i+1 < len(glyphs) && glyphs[i+1].Y == g.Y {
			advance = glyphs[i+1].X - g.X
		}
		if advance < 0 {
			return nil, fmt.Errorf("原始下划线需要反向字形的进位")
		}
		if len(lines) == 0 || lines[len(lines)-1].y != g.Y {
			lines = append(lines, line{y: g.Y, left: g.X, right: g.X, size: g.FontSize})
		}
		l := &lines[len(lines)-1]
		if l.size != g.FontSize {
			return nil, fmt.Errorf("原始下划线的同一行含多个字号")
		}
		l.left = min(g.X, l.left)
		l.right = max(g.X+advance, l.right)
		if !skip {
			continue
		}
		box, found, err := codec.PathCoordinateBounds(ctx, g.Commands)
		if err != nil {
			return nil, err
		}
		if !found || advance == 0 || -float32(box[1]) < top || -float32(box[3]) > top+thickness {
			continue
		}
		band := render.PathOperand{Shape: render.Rectangle, Matrix: [6]float32{1, 0, g.X, 0, 1, g.Y + top*g.FontSize}, Width: advance, Height: thickness * g.FontSize}
		outline := render.PathOperand{Shape: render.Path, Matrix: [6]float32{g.FontSize, 0, g.X, 0, -g.FontSize, g.Y}, Data: g.Commands}
		cut, err := render.CombinePaths(ctx, render.PathIntersect, []render.PathOperand{outline, band})
		if err != nil {
			return nil, err
		}
		if len(cut.Data) != 0 {
			pad := thickness * g.FontSize
			l.gaps = append(l.gaps, [2]float32{cut.Bounds[0] - pad, cut.Bounds[2] + pad})
		}
	}
	var rects []codec.TextDecorationRect
	for _, l := range lines {
		h := thickness * l.size
		add := func(lo, hi float32) {
			if hi > lo && (len(l.gaps) == 0 || hi-lo >= h) {
				rects = append(rects, codec.TextDecorationRect{Bounds: codec.Bounds{X: lo, Y: float32(math.Floor(float64(l.y)+.5)) + top*l.size, Width: hi - lo, Height: h}})
			}
		}
		slices.SortFunc(l.gaps, func(a, b [2]float32) int { return cmp.Compare(a[0], b[0]) })
		left := l.left
		for _, gap := range l.gaps {
			add(left, min(gap[0], l.right))
			left = max(left, gap[1])
			if left >= l.right {
				break
			}
		}
		add(left, l.right)
	}
	return rects, nil
}

// underlineSkipInk reads the final decoration inputs before using font defaults.
// Shared text styles are applied to their owning record, followed by character style.
func (b *frameBuilder) underlineSkipInk(ctx context.Context, id codec.ID, occurrence codec.InstanceOccurrence, run map[string]any) (bool, error) {
	skip := true
	apply := func(field string, value any) error {
		switch field {
		case "textDecorationSkipInk":
			v, ok := value.(bool)
			if ok {
				skip = v
				return nil
			}
		case "textDecorationStyle":
			if value == "SOLID" {
				return nil
			}
		case "textDecorationFillPaints":
			if paints, ok := value.([]any); ok && len(paints) == 0 {
				return nil
			}
		case "textUnderlineOffset", "textDecorationThickness":
			v, _ := value.(map[string]any)
			if v["units"] == "RAW" && v["value"] == float32(0) {
				return nil
			}
		default:
			return nil
		}
		return fmt.Errorf("下划线字段 %s 需要自定义装饰绘制", field)
	}
	applyMap := func(fields map[string]any) error {
		for k, v := range fields {
			if err := apply(k, v); err != nil {
				return err
			}
		}
		return nil
	}
	err := b.doc.VisitFields(ctx, id, func(f *kiwi.Field, raw []byte) error {
		switch f.Name {
		case "textDecorationSkipInk", "textDecorationStyle", "textDecorationFillPaints", "textUnderlineOffset", "textDecorationThickness":
			v, err := f.DecodeValue(ctx, raw, 4096)
			if err != nil {
				return err
			}
			return apply(f.Name, v)
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	style, err := b.styles.TextStyle(ctx, id)
	if err != nil {
		return false, err
	}
	if err = applyMap(style.Fields); err != nil {
		return false, err
	}
	for _, edit := range occurrence.Edits {
		if err = applyMap(edit.Typography); err != nil {
			return false, err
		}
		if ref, ok := edit.Typography["styleIdForText"].(map[string]any); ok {
			style, err = b.styles.OccurrenceTextStyle(ctx, ref)
			if err != nil {
				return false, err
			}
			if err = applyMap(style.Fields); err != nil {
				return false, err
			}
		}
	}
	if ref, ok := run["styleIdForText"].(map[string]any); ok {
		style, err = b.styles.OccurrenceTextStyle(ctx, ref)
		if err != nil {
			return false, err
		}
		if err = applyMap(style.Fields); err != nil {
			return false, err
		}
	}
	err = applyMap(run)
	return skip, err
}
