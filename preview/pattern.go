package preview

import (
	"context"
	"fmt"
	"math"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

const maxPatternTileSide = 10_000_000

func (b *frameBuilder) applyShapePaint(ctx context.Context, owner figcodec.ID, paint figcodec.Paint, draw *figrender.Draw) error {
	switch paint.Kind {
	case "SOLID":
		draw.ARGB = argb(paint.Color, paint.Opacity)
		return nil
	case "NOISE", "CUSTOM":
		// 旧画布为这类回退颜料单独设置 fill.opacity，覆盖原始 color.a。
		paint.Color.A = 1
		draw.ARGB = argb(paint.Color, paint.Opacity)
		return nil
	case "PATTERN":
		pattern, err := b.patternPicture(ctx, owner, paint)
		if err != nil {
			return err
		}
		if pattern == nil {
			// TS worker 对缺失、自引用、无尺寸和递归图案使用颜料自身颜色。
			paint.Color.A = 1
			draw.ARGB = argb(paint.Color, paint.Opacity)
			return nil
		}
		if draw.Op != figrender.Rectangle && draw.Op != figrender.Ellipse && draw.Op != figrender.Path && draw.Op != figrender.Text {
			return fmt.Errorf("图案填充需要可记录的形状轮廓")
		}
		draw.Pattern = pattern
		draw.ARGB = argb(figcodec.Color{A: 1}, paint.Opacity)
		return nil
	case "GRADIENT_LINEAR", "GRADIENT_RADIAL", "GRADIENT_ANGULAR", "GRADIENT_DIAMOND":
		if paint.Gradient == nil {
			return fmt.Errorf("渐变填充缺少渐变参数")
		}
		draw.Gradient = gradientDraw(paint)
		draw.ARGB = 0xff000000
		return nil
	case "IMAGE":
		if err := figcodec.CheckImagePaint(paint); err != nil {
			return err
		}
		switch paint.ImageMode {
		case "FIT":
			draw.ImageFit = figrender.ImageContain
		case "TILE":
			draw.ImageFit = figrender.ImageTile
		}
		var err error
		draw.PaintImage, err = b.loadImage(ctx, paint.ImageHash)
		if err != nil {
			return err
		}
		draw.ImageGrayscale = paint.ImageAdjustments.Grayscale()
		draw.ImageColorManaged = paint.ImageColorManaged
		draw.ImageCrop, draw.ImageTurn, draw.ImageScale = paint.ImageTransform, paint.ImageRotation, paint.ImageScale
		draw.ARGB = argb(figcodec.Color{R: 1, G: 1, B: 1, A: 1}, paint.Opacity)
		return nil
	default:
		return fmt.Errorf("该填充类型需要额外渲染能力: %s", paint.Kind)
	}
}

func (b *frameBuilder) patternPicture(ctx context.Context, owner figcodec.ID, paint figcodec.Paint) (*figrender.PicturePattern, error) {
	if paint.PatternSource == nil || *paint.PatternSource == owner {
		return nil, nil
	}
	sourceID := *paint.PatternSource
	source, found := b.doc.Node(sourceID)
	if !found || source.Width <= 0 || source.Height <= 0 {
		return nil, nil
	}
	if b.patternStack[sourceID] {
		return nil, nil
	}
	if len(b.patternStack) >= 32 {
		return nil, fmt.Errorf("图案 %s 的引用层数超限", sourceID)
	}
	var err error
	source, err = b.layout.measure(ctx, source)
	if err != nil {
		return nil, err
	}
	if source.Width <= 0 || source.Height <= 0 {
		return nil, nil
	}

	scale := float32(1)
	if paint.PatternScale != nil && *paint.PatternScale > 0 {
		scale = *paint.PatternScale
	}
	spacing := figcodec.PaintVector{}
	if paint.PatternSpacingVector != nil {
		spacing = *paint.PatternSpacingVector
	}
	scaledWidth, scaledHeight := source.Width*scale, source.Height*scale
	gapX, gapY := scaledWidth*spacing.X, scaledHeight*spacing.Y
	width, height := scaledWidth+gapX, scaledHeight+gapY
	if !validPatternSize(width) || !validPatternSize(height) || !validPatternSize(scale) {
		return nil, fmt.Errorf("图案 %s 的图块尺寸无效", sourceID)
	}

	x := patternAlignmentOffset(paint.PatternHorizontalAlignment, gapX, scaledWidth, false)
	y := patternAlignmentOffset(paint.PatternVerticalAlignment, gapY, scaledHeight, true)
	positions := [][2]float32{{x, y}}
	switch paint.PatternTileType {
	case "HORIZONTAL_HEXAGONAL":
		positions = append(positions, [2]float32{x + width/2, y + height/2})
	case "VERTICAL_HEXAGONAL":
		positions = append(positions, [2]float32{x + width/2, y - height/2})
	}

	if b.patternStack == nil {
		b.patternStack = make(map[figcodec.ID]bool)
	}
	b.patternStack[sourceID] = true
	defer delete(b.patternStack, sourceID)

	pattern := &figrender.PicturePattern{Width: width, Height: height}
	for _, position := range positions {
		transform := [6]float32{scale, 0, position[0], 0, scale, position[1]}
		draws, err := b.capturePatternSource(ctx, source, transform)
		if err != nil {
			return nil, fmt.Errorf("记录图案源 %s: %w", sourceID, err)
		}
		pattern.Draws = append(pattern.Draws, draws...)
	}
	b.patternDraws += len(pattern.Draws)
	if err := b.checkDrawLimit(0); err != nil {
		return nil, err
	}
	return pattern, nil
}

func validPatternSize(value float32) bool {
	return value > 0 && value <= maxPatternTileSide && !float32NonFinite(value)
}

func float32NonFinite(value float32) bool {
	return math.IsNaN(float64(value)) || math.IsInf(float64(value), 0)
}

func patternAlignmentOffset(alignment string, gap, sourceSize float32, vertical bool) float32 {
	switch alignment {
	case "CENTER":
		if vertical {
			return -sourceSize / 2
		}
		return -gap / 2
	case "END":
		return -gap
	default:
		return 0
	}
}

func (b *frameBuilder) capturePatternSource(ctx context.Context, source figcodec.Node, transform [6]float32) ([]figrender.Draw, error) {
	outer := b.frame.Draws
	b.frame.Draws = nil
	// 图块只记录源图层自身可填充的轮廓。组、布尔运算、组件等在旧画布
	// 的 drawNodeFill 中走边框盒，不递归绘制子层、标签、描边或阴影。
	var err error
	switch source.SceneKind() {
	case "LINE":
	case "SHAPE_WITH_TEXT":
		err = b.capturePatternShapeWithText(ctx, source, transform)
	case "VECTOR":
		source.Kind = "VECTOR"
		err = b.draw(ctx, source, transform, nil, nil, false, false)
	case "TEXT", "ELLIPSE", "POLYGON", "STAR":
		err = b.draw(ctx, source, transform, nil, nil, false, false)
	default:
		source.Kind = "RECTANGLE"
		err = b.draw(ctx, source, transform, nil, nil, false, false)
	}
	draws := b.frame.Draws
	b.frame.Draws = outer
	if err != nil {
		return nil, err
	}
	return draws, nil
}

func (b *frameBuilder) capturePatternShapeWithText(ctx context.Context, source figcodec.Node, transform [6]float32) error {
	g, err := b.doc.GeneratedFrame(ctx, source.ID)
	if err != nil {
		return err
	}
	kind, _ := g.Fields["shapeWithTextType"].(string)
	shape, _, err := jamShape(kind, source.Width, source.Height, source.Radius)
	if err != nil {
		return err
	}
	fills, err := b.layerPaints(ctx, source.ID, nil, false)
	if err != nil {
		return err
	}
	if err := b.resolvePaintVariables(ctx, source.ID, fills, nil); err != nil {
		return err
	}
	draw := figrender.Draw{Op: figrender.Path, Transform: transform, Width: source.Width, Height: source.Height}
	return b.drawVectorPaints(ctx, source.ID, draw, fills, []figcodec.GeometryPath{{Commands: shape}}, [2]float64{1, 1})
}
