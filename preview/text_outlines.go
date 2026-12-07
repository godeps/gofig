package preview

import (
	"context"
	"math"
	"slices"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func (b *frameBuilder) drawTextOutlines(ctx context.Context, node figcodec.Node, transform [6]float32, outlines []figcodec.TextOutline, decorations []figcodec.Bounds, paints []figcodec.Paint) error {
	snap := !slices.ContainsFunc(outlines, func(glyph figcodec.TextOutline) bool { return glyph.Rotation != 0 })
	weight, _ := figcodec.RecordedFontFace(node.FontFamily, node.FontStyle, nil)
	hard := node.FontSize == 20 && weight == 400
	for _, paint := range paints {
		if !visiblePaint(paint) {
			continue
		}
		for _, glyph := range outlines {
			if err := b.drawGlyph(ctx, node, transform, glyph, paint, snap, hard); err != nil {
				return err
			}
		}
		if snap && !node.TextFormat.Appearance.HasColor && node.TextFormat.Decoration != "" && node.TextFormat.Decoration != "NONE" {
			for _, rect := range decorations {
				if err := b.drawDecorationRect(ctx, node, transform, rect, paint, node.TextFormat); err != nil {
					return err
				}
			}
		}
	}
	if snap && node.TextFormat.Appearance.HasColor && node.TextFormat.Decoration != "" && node.TextFormat.Decoration != "NONE" {
		for _, rect := range decorations {
			if err := b.drawDecorationRect(ctx, node, transform, rect, figcodec.Paint{}, node.TextFormat); err != nil {
				return err
			}
		}
	}
	return b.drawSavedEmoji(ctx, transform, outlines, snap)
}

func (b *frameBuilder) drawStyledOutlines(ctx context.Context, node figcodec.Node, transform [6]float32, glyphs []figcodec.TextOutline,
	rects []figcodec.TextDecorationRect, ids []uint32, base figcodec.Paint, paints map[uint32]figcodec.Paint,
	styles map[uint32]figcodec.TextRunStyle, weight int) error {
	hard := node.FontSize == 20 && weight == 400
	for i, glyph := range glyphs {
		paint := base
		if len(styles[ids[i]].Fills) != 0 {
			paint = paints[ids[i]]
		}
		if err := b.drawGlyph(ctx, node, transform, glyph, paint, true, hard); err != nil {
			return err
		}
	}
	for _, rect := range rects {
		paint := base
		if len(styles[rect.StyleID].Fills) != 0 {
			paint = paints[rect.StyleID]
		}
		if err := b.drawDecorationRect(ctx, node, transform, rect.Bounds, paint, styles[rect.StyleID].Node.TextFormat); err != nil {
			return err
		}
	}
	return b.drawSavedEmoji(ctx, transform, glyphs, true)
}

func (b *frameBuilder) drawGlyph(ctx context.Context, node figcodec.Node, transform [6]float32, glyph figcodec.TextOutline,
	paint figcodec.Paint, snap, hard bool) error {
	if glyph.Emoji != "" || len(glyph.Commands) == 0 || !visiblePaint(paint) {
		return nil
	}
	if err := b.checkDrawLimit(1); err != nil {
		return err
	}
	y := glyph.Y
	if snap {
		y = float32(math.Floor(float64(y) + .5))
	}
	sin, cos := math.Sincos(float64(glyph.Rotation))
	c := glyph.FontSize * float32(cos)
	s := -glyph.FontSize * float32(sin)
	pose := [6]float32{c, s, glyph.X, s, -c, y}
	commands, drawTransform := glyph.Commands, multiply(transform, pose)
	if paint.Kind != "SOLID" {
		var err error
		commands, err = figcodec.TransformPath(ctx, commands, pose)
		if err != nil {
			return err
		}
		drawTransform = transform
	}
	draw := figrender.Draw{
		Op: figrender.Path, Transform: drawTransform,
		Width: node.Width, Height: node.Height, Encoded: commands,
		HardCoverage: hard,
	}
	if err := b.setTextPaint(ctx, node.ID, &draw, paint); err != nil {
		return err
	}
	b.frame.Draws = append(b.frame.Draws, draw)
	return nil
}

func (b *frameBuilder) drawDecorationRect(ctx context.Context, node figcodec.Node, transform [6]float32, rect figcodec.Bounds, paint figcodec.Paint, format figcodec.TextFormat) error {
	if format.Appearance.HasColor {
		paint = figcodec.Paint{Kind: "SOLID", Visible: true, Opacity: 1, Color: format.Appearance.Color}
	}
	if !visiblePaint(paint) {
		return nil
	}
	if err := b.checkDrawLimit(1); err != nil {
		return err
	}
	draw := figrender.Draw{Op: figrender.Rectangle, Transform: multiply(transform, [6]float32{1, 0, rect.X, 0, 1, rect.Y}),
		Width: rect.Width, Height: rect.Height, ARGB: argb(paint.Color, paint.Opacity)}
	if paint.Kind != "SOLID" {
		draw.Transform, draw.Width, draw.Height = transform, node.Width, node.Height
		draw.DecorationBounds = &[4]float32{rect.X, rect.Y, rect.Width, rect.Height}
		if err := b.setTextPaint(ctx, node.ID, &draw, paint); err != nil {
			return err
		}
	}
	if format.Decoration == "UNDERLINE" {
		draw.DecorationPaint = decorationPaint(format)
	}
	setShadowPaint(&draw, paint)
	b.frame.Draws = append(b.frame.Draws, draw)
	return nil
}

// drawSavedEmoji paints each colored glyph once above the text fills. Its square
// spans from 0.93 em above the archived baseline to 0.07 em below it.
func (b *frameBuilder) drawSavedEmoji(ctx context.Context, transform [6]float32, glyphs []figcodec.TextOutline, snap bool) error {
	for _, g := range glyphs {
		if g.Emoji == "" {
			continue
		}
		if err := b.checkDrawLimit(1); err != nil {
			return err
		}
		data, err := b.layout.renderer.EmojiImage(ctx, g.Emoji)
		if err != nil {
			return err
		}
		y := g.Y
		if snap {
			y = float32(math.Floor(float64(y) + .5))
		}
		sin, cos := math.Sincos(-float64(g.Rotation))
		pose := [6]float32{float32(cos), -float32(sin), g.X, float32(sin), float32(cos), y}
		pose = multiply(pose, [6]float32{1, 0, 0, 0, 1, -.93 * g.FontSize})
		b.frame.Draws = append(b.frame.Draws, figrender.Draw{Op: figrender.Image, Transform: multiply(transform, pose), Width: g.FontSize, Height: g.FontSize, ARGB: 0xffffffff, Encoded: data, ImageFit: figrender.ImageContain, CastsShadow: true})
	}
	return nil
}
