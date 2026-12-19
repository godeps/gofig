// Package render 定义 Go 画布向原生绘制和布局模块提交的批次。
package render

import (
	"context"
	"errors"
	"math"
	"strings"
	"unicode/utf8"
)

// Operation 表示画布绘制操作。
type Operation uint8

// RasterFormat 表示预览的输出编码。
type RasterFormat uint8

const (
	FormatPNG RasterFormat = iota + 1
	FormatJPEG
	FormatWebP
	// FormatReferenceJPEG 以模型参考图的固定品质 85 编码。
	FormatReferenceJPEG
)

const (
	// Rectangle 绘制矩形或圆角矩形。
	Rectangle Operation = iota + 1
	// Ellipse 绘制椭圆。
	Ellipse
	// Image 封面裁切并绘制位图。
	Image
	// Text 绘制可换行的文字段落。
	Text
	// BeginOpacityGroup 为图层子树建立统一透明度。有宽高时按变换指定图层范围。
	BeginOpacityGroup
	// BeginClip 限制后续绘制在容器的局部区域内。
	BeginClip
	// EndGroup 恢复开始分组前的绘制状态。
	EndGroup
	// Path 绘制 FIG 的原生路径命令。
	Path
	// BeginEffectGroup 合成阴影、模糊或轮廓混合图层。
	BeginEffectGroup
	// ShadowShape 用几何轮廓绘制矩形或椭圆的阴影。
	ShadowShape
	// FillLayer 用不透明颜色覆盖当前图层。
	FillLayer
	// BackdropBlur 用图层轮廓裁切并过滤当前合成层已有的像素。
	BackdropBlur
	// Noise draws an archived noise effect in local coordinates inside its node clip.
	Noise
)

// NoiseParameters describes the published editor's deterministic noise samples.
type NoiseParameters struct {
	Color         [4]float32
	Density, Size float32
}

// Draw 包含一次绘制的局部几何、仿射变换、颜色及资源。
type Draw struct {
	Noise            *NoiseParameters
	Blend            BlendMode
	MaskLayer        MaskLayer
	Op               Operation
	Transform        [6]float32
	Width            float32
	Height           float32
	Radius           float32
	Arc              *EllipseArc
	StrokeWidth      float32
	StrokeAlign      string
	StrokeCap        string
	StrokeJoin       string
	StrokeMiterLimit *float32
	StrokeDashes     []float32
	StrokeSides      *[4]float32
	StrokeRadii      [4]float32
	FittedLine       bool
	ARGB             uint32
	Encoded          []byte
	// PaintImage 为文字或路径提供按图层边界取样的图片着色器。
	PaintImage       []byte
	ImageFit         ImageFit
	ImageOval        bool
	ImageCrop        *[6]float32
	ImageTurn        float32
	ImageScale       float32
	Characters       string
	TextRuns         []TextRun
	LineOffsets      []float32 // Vertical adjustments to already shaped paragraph lines.
	FontFamily       string
	NamedPostScript  string
	FontSize         float32
	LineHeight       float32
	LetterSpacing    float32
	ParagraphSpacing float32
	ParagraphIndent  float32
	FontWeight       uint16
	FontItalic       bool
	FontFeatures     []FontFeature
	TextAlign        string
	TextValign       string
	TextRTL          bool
	Decoration       string
	DecorationPaint  DecorationPaint
	// DecorationBounds 使归档下划线沿用整层的着色坐标。
	DecorationBounds *[4]float32
	Truncate         bool
	MaxLines         int32
	Gradient         *Gradient
	Pattern          *PicturePattern
	EvenOdd          bool
	ClipOutside      bool
	ClipOval         bool
	HardCoverage     bool
	CastsShadow      bool
	OpaquePaint      bool
	ShadowStroke     bool
	Effect           *Effect

	FontAxes            []FontAxis
	DetachedOpticalSize bool

	ImageGrayscale    bool
	ImageColorManaged bool

	// CornerRadii 按左上、右上、右下、左下排列。
	CornerRadii        [4]float32
	IndependentCorners bool
	CornerSmoothing    float32
}

// PicturePattern 保存一个可重复的局部矢量图块；Draws 使用图块坐标且不修改源 FIG。
type PicturePattern struct {
	Width, Height float32
	Draws         []Draw
}

// TextRun 保存一段显示文本的样式。End 为 UTF-8 字节边界，区间从前一段结束处开始。
type TextRun struct {
	End                                 int
	ARGB                                uint32
	FontFamily, NamedPostScript         string
	FontSize, LineHeight, LetterSpacing float32
	FontWeight                          uint16
	FontItalic                          bool
	FontFeatures                        []FontFeature
	Decoration                          string
	FontAxes                            []FontAxis
	DetachedOpticalSize                 bool
	DecorationPaint                     DecorationPaint
}

// DecorationPaint carries optional underline geometry and a foreground override.
// The default uses the typeface metrics and follows the text color.
type DecorationPaint struct {
	Style                                         string
	Color                                         uint32
	Thickness, Offset                             float32
	HasColor, HasThickness, HasOffset, Continuous bool
}

// MaskLayer 指定透明合成组在恢复时如何应用蒙版。
type MaskLayer uint8

const (
	// MaskDstIn 将本组的不透明度应用到目标内容。
	MaskDstIn MaskLayer = iota + 1
	// MaskLuma 将本组的预乘亮度转换为不透明度。
	MaskLuma
)

// EffectMode 指定原生效果或其中一个合成阶段。
type EffectMode uint8

const (
	EffectDrop EffectMode = iota + 1
	EffectInner
	EffectBlur
	EffectDecalBlur
	EffectErase
	EffectTint
)

// Effect 保存效果本地坐标的参数及合成颜色。
type Effect struct {
	Mode                           EffectMode
	Color                          [4]float32
	Sigma, X, Y, Spread            float32
	Outset, Inset                  float32
	Oval, Ring, Knockout, Isolated bool
}

// FontFeature 为文字绘制指定 OpenType 特性。
type FontFeature struct {
	Tag     string
	Enabled bool
}

// EllipseArc 描述用弧度表示的椭圆扇形或环形。
type EllipseArc struct{ Start, End, Inner float32 }

// ImageFit 描述图片像素在填充形状内的摆放方式。
type ImageFit uint8

const (
	ImageFill ImageFit = iota
	ImageContain
	ImageTile
)

// Gradient 保存着色器的类型、局部矩阵及有序锚点。
type Gradient struct {
	Kind      uint8
	Transform [6]float32
	Stops     []GradientStop
}

const (
	GradientLinear uint8 = iota + 1
	GradientRadial
	GradientAngular
	GradientDiamond
)

// GradientStop 保存渐变锚点的位置和预览颜色。
type GradientStop struct {
	Position float32
	ARGB     uint32
}

// Frame 是按绘制顺序提交的画布预览。
type Frame struct {
	Width, Height  int
	BackgroundARGB uint32
	Draws          []Draw
}

// FlexDirection 为自动布局的排列方向。
type FlexDirection uint8

const (
	// Row 水平排列元素。
	Row FlexDirection = iota + 1
	// Column 垂直排列元素。
	Column
)

// FlexFrame 描述固定尺寸或由内容决定尺寸的自动布局容器。
type FlexFrame struct {
	Direction       FlexDirection
	Width           float32
	Height          float32
	Gap             float32
	CrossGap        float32
	Padding         [4]float32
	Justify         string
	Align           string
	HugWidth        bool
	HugHeight       bool
	Wrap            bool
	DistributeLines bool
	RTL             bool
	Limits          FlexLimits
}

// FlexItem 描述布局子项的初始尺寸及剩余空间占比。
type FlexItem struct {
	Width, Height, Grow float32
	AlignSelf           string
	Stretch             bool
	AutoWidth           bool
	AutoHeight          bool
	AspectRatio         float32
	Limits              FlexLimits
}

// FlexLimits 描述 Yoga 容器或子项的轴限制。
type FlexLimits struct {
	MinWidth, MinHeight, MaxWidth, MaxHeight *float32
}

// Layout 描述一个子项布局后的坐标和尺寸。
type Layout struct {
	X, Y, Width, Height float32
}

// CalculateFlex 返回自动布局的子图层位置。
func CalculateFlex(ctx context.Context, frame FlexFrame, items []FlexItem) ([]Layout, error) {
	_, placements, err := MeasureFlex(ctx, frame, items)
	return placements, err
}

// ErrUnavailable 表示原生画布构建不可用。
var ErrUnavailable = errors.New("当前构建未包含原生 FIG 渲染")

// encodedSpan identifies storage already shared by the document's image and
// outline loaders. Equal-looking independent buffers still consume their own
// budget. The frame keeps every backing slice live until the native call exits.
type encodedSpan struct {
	start  *byte
	length int
}

func sourceSpan(data []byte) encodedSpan {
	return encodedSpan{&data[0], len(data)}
}

func (f Frame) validate(ctx context.Context) error {
	_, err := f.rasterSampling(ctx, false)
	return err
}

// The review worker delivers images up to 8192 per side and 32 million pixels.
// Supersample only when the high-resolution surface and nested offscreen layers
// also fit the renderer's existing allocation budgets.
func (f Frame) rasterSampling(ctx context.Context, review bool) (int, error) {
	return f.rasterPlan(ctx, review, nil)
}

func (f Frame) rasterPlan(ctx context.Context, review bool, precise *bool) (int, error) {
	var foregroundBlur bool
	edge, pixels := 4096, 16<<20
	if review {
		edge, pixels = 8192, 32_000_000
	}
	if f.Width <= 0 || f.Height <= 0 || f.Width > edge || f.Height > edge || f.Width*f.Height > pixels {
		return 0, errors.New("FIG 预览尺寸或绘制数超限")
	}
	var payload int
	var noiseCells int64
	shared := make(map[encodedSpan]bool)
	var peak int64
	var count int
	var validateRange func([]Draw, int) error
	validateRange = func(draws []Draw, depth int) error {
		if depth > 32 {
			return errors.New("FIG 图案颜料递归超限")
		}
		groups := make([]int64, 0, 16)
		var layers int64
		for _, draw := range draws {
			if err := ctx.Err(); err != nil {
				return err
			}
			count++
			if count > 200_000 {
				return errors.New("FIG 预览尺寸或绘制数超限")
			}
			if !validDraw(draw) {
				return errors.New("FIG 预览绘制参数无效")
			}
			switch draw.Op {
			case BeginOpacityGroup, BeginEffectGroup:
				if draw.Op == BeginEffectGroup && draw.Effect.Mode == EffectBlur {
					foregroundBlur = true
				}
				bytes := layerBytes(f, draw)
				layers += bytes
				peak = max(peak, layers)
				if layers > 128<<20 {
					return errors.New("FIG 预览透明合成缓冲超限")
				}
				groups = append(groups, bytes)
			case Noise:
				noiseCells += draw.noiseSamples()
				if noiseCells > 4_000_000 {
					return errors.New("FIG 噪点采样数量超限")
				}
			case BackdropBlur:
				// 背景滤镜在本次绘制内立即还原，仍与外层的缓冲共同计入峰值。
				peak = max(peak, layers+layerBytes(f, draw))
				if peak > 128<<20 {
					return errors.New("FIG 预览透明合成缓冲超限")
				}
			case BeginClip:
				groups = append(groups, 0)
			case EndGroup:
				if len(groups) == 0 {
					return errors.New("FIG 预览绘制分组不匹配")
				}
				layers -= groups[len(groups)-1]
				groups = groups[:len(groups)-1]
			}
			if len(groups) > 512 {
				return errors.New("FIG 预览绘制分组超限")
			}
			if len(draw.Encoded) != 0 {
				switch draw.Op {
				case Image, Path, BeginClip, BackdropBlur:
					key := sourceSpan(draw.Encoded)
					if !shared[key] {
						shared[key] = true
						payload += len(draw.Encoded)
					}
				default:
					payload += len(draw.Encoded)
				}
			}
			if len(draw.PaintImage) != 0 {
				key := sourceSpan(draw.PaintImage)
				if !shared[key] {
					shared[key] = true
					payload += len(draw.PaintImage)
				}
			}
			payload += len(draw.Characters) + len(draw.FontFamily) + len(draw.NamedPostScript) +
				5*len(draw.FontFeatures) + 8*len(draw.FontAxes) + 4*len(draw.StrokeDashes) + 4*len(draw.LineOffsets)
			for _, run := range draw.TextRuns {
				payload += 48 + len(run.FontFamily) + len(run.NamedPostScript) + 5*len(run.FontFeatures) + 8*len(run.FontAxes)
			}
			if draw.Gradient != nil {
				payload += len(draw.Gradient.Stops) * 8
			}
			if payload > 160<<20 {
				return errors.New("FIG 预览素材超限")
			}
			if draw.Pattern != nil {
				if err := validateRange(draw.Pattern.Draws, depth+1); err != nil {
					return err
				}
			}
		}
		if len(groups) != 0 {
			return errors.New("FIG 预览绘制分组不匹配")
		}
		return nil
	}
	if err := validateRange(f.Draws, 0); err != nil {
		return 0, err
	}
	if review && f.Width*f.Height <= (16<<20)/4 && peak <= (128<<20)/4 {
		if precise != nil {
			*precise = foregroundBlur && f.precisionFits(peak, 2)
		}
		return 2, ctx.Err()
	}
	if precise != nil {
		*precise = foregroundBlur && f.precisionFits(peak, 1)
	}
	return 1, ctx.Err()
}

// F16 doubles offscreen storage and requires a final N32 conversion.
// Keep the ordinary renderer when the additional buffers exceed the budget.
func (f Frame) precisionFits(peak int64, sampling int) bool {
	pixels := int64(f.Width) * int64(f.Height)
	return (peak*2+pixels*8)*int64(sampling*sampling)+pixels*4 <= 128<<20
}

// noiseStep mirrors CanvasKit's per-node grid and its 12,000-cell area budget.
func (d Draw) noiseStep() float64 {
	return max(2, math.Round(float64(d.Noise.Size)*8), math.Ceil(math.Sqrt(float64(d.Width)*float64(d.Height)/12_000)))
}

func (d Draw) noiseSamples() int64 {
	step := d.noiseStep()
	return int64(math.Ceil(float64(d.Width)/step)) * int64(math.Ceil(float64(d.Height)/step))
}

func invalidNoiseColor(color [4]float32) bool {
	for i, v := range color {
		if !finite(v) || (i < 3 && (v < 0 || v > 1)) {
			return true
		}
	}
	return false
}

func validDraw(draw Draw) bool {
	if int(draw.Blend) >= len(blendNames) || draw.Blend != 0 && (draw.Op == BeginClip || draw.MaskLayer != 0 || draw.Op == EndGroup) {
		return false
	}
	if draw.MaskLayer > MaskLuma || draw.MaskLayer != 0 && draw.Op != BeginOpacityGroup {
		return false
	}
	if (len(draw.TextRuns) != 0 || len(draw.LineOffsets) != 0) && draw.Op != Text {
		return false
	}
	if draw.Op < Rectangle || draw.Op > Noise || !length(draw.Width) || !length(draw.Height) ||
		!length(draw.Radius) || !length(draw.StrokeWidth) {
		return false
	}
	if draw.IndependentCorners || draw.CornerSmoothing != 0 {
		if (draw.Op != Rectangle && draw.Op != BeginClip && draw.Op != BackdropBlur && (draw.Op != ShadowShape || draw.Effect == nil || draw.Effect.Oval) && (draw.Op != Image || draw.ImageOval)) ||
			!finite(draw.CornerSmoothing) || draw.CornerSmoothing < 0 || draw.CornerSmoothing > 1 {
			return false
		}
		for _, radius := range draw.CornerRadii {
			if !length(radius) {
				return false
			}
		}
	}
	if draw.ClipOval && ((draw.Op != BeginClip && draw.Op != BackdropBlur) || len(draw.Encoded) != 0) {
		return false
	}
	if arc := draw.Arc; arc != nil && ((draw.Op != Ellipse && (draw.Op != Image || !draw.ImageOval) && !draw.ClipOval) ||
		!finite(arc.Start) || !finite(arc.End) || !finite(arc.Inner) || arc.Inner < 0 || arc.Inner > 1) {
		return false
	}
	if r := draw.DecorationBounds; r != nil && (draw.Op != Rectangle || !finite(r[0]) || !finite(r[1]) || !length(r[2]) || !length(r[3])) {
		return false
	}
	if draw.StrokeMiterLimit != nil && !length(*draw.StrokeMiterLimit) {
		return false
	}
	if !validStroke(draw) {
		return false
	}
	for _, value := range draw.Transform {
		if !finite(value) {
			return false
		}
	}
	if gradient := draw.Gradient; gradient != nil {
		if (draw.Op != Rectangle && draw.Op != Ellipse && draw.Op != Path && draw.Op != Text) || len(draw.PaintImage) != 0 || gradient.Kind < GradientLinear ||
			gradient.Kind > GradientDiamond || len(gradient.Stops) < 2 || len(gradient.Stops) > 512 {
			return false
		}
		for _, coordinate := range gradient.Transform {
			if !finite(coordinate) {
				return false
			}
		}
		var previous float32
		for _, stop := range gradient.Stops {
			if !finite(stop.Position) || stop.Position < previous || stop.Position > 1 {
				return false
			}
			previous = stop.Position
		}
	}
	if len(draw.PaintImage) != 0 {
		if (draw.Op != Text && draw.Op != Path && draw.DecorationBounds == nil) || len(draw.PaintImage) > 64<<20 || !validImageSampling(draw) {
			return false
		}
	}
	if pattern := draw.Pattern; pattern != nil {
		if draw.Gradient != nil || len(draw.PaintImage) != 0 || draw.Op != Rectangle && draw.Op != Ellipse && draw.Op != Path && draw.Op != Text ||
			!length(pattern.Width) || pattern.Width == 0 || !length(pattern.Height) || pattern.Height == 0 {
			return false
		}
	}
	if draw.Op == Noise || draw.Noise != nil {
		n := draw.Noise
		if draw.Op != Noise || n == nil || !finite(n.Size) || !finite(n.Density) || n.Density < 0 || n.Density > 1 || invalidNoiseColor(n.Color) {
			return false
		}
		return draw.noiseSamples() <= 65_536
	}
	if draw.Op == BeginEffectGroup || draw.Op == ShadowShape {
		return validEffect(draw)
	}
	if draw.Op == BackdropBlur {
		effect := draw.Effect
		return effect != nil && *effect == (Effect{Mode: EffectBlur, Sigma: effect.Sigma}) &&
			effect.Sigma > 0 && effect.Sigma <= 4096 && draw.Blend == 0 && len(draw.Encoded) <= 16<<20 &&
			!draw.ClipOutside && draw.StrokeWidth == 0
	}
	if draw.Effect != nil {
		return false
	}
	switch draw.Op {
	case Path:
		return draw.FittedLine || len(draw.Encoded) != 0 && len(draw.Encoded) <= 16<<20
	case BeginClip:
		return len(draw.Encoded) <= 16<<20
	case Image:
		return len(draw.Encoded) != 0 && len(draw.Encoded) <= 64<<20 && len(draw.PaintImage) == 0 && validImageSampling(draw)
	case Text:
		return draw.FontSize > 0 && draw.FontSize <= 2048 && len(draw.Characters) <= 1<<20 && len(draw.FontFamily) < 1024 && len(draw.NamedPostScript) <= 255 && utf8.ValidString(draw.NamedPostScript) &&
			length(draw.LineHeight) && finite(draw.LetterSpacing) && math.Abs(float64(draw.LetterSpacing)) <= 10_000_000 &&
			length(draw.ParagraphSpacing) && length(draw.ParagraphIndent) &&
			validFontFeatures(draw.FontFeatures) && validFontAxes(draw.FontAxes) && validTextRuns(draw)
	default:
		return true
	}
}

func validImageSampling(draw Draw) bool {
	if draw.ImageFit > ImageTile || !finite(draw.ImageTurn) || !finite(draw.ImageScale) || draw.ImageScale < 0 {
		return false
	}
	if draw.ImageCrop != nil {
		for _, coordinate := range *draw.ImageCrop {
			if !finite(coordinate) {
				return false
			}
		}
	}
	return true
}

func validTextRuns(draw Draw) bool {
	if len(draw.LineOffsets) > 4096 || len(draw.LineOffsets) != 0 && strings.Contains(draw.Characters, "\n") {
		return false
	}
	for _, offset := range draw.LineOffsets {
		if !finite(offset) || math.Abs(float64(offset)) > 10_000_000 {
			return false
		}
	}
	if len(draw.TextRuns) == 0 {
		return true
	}
	if len(draw.TextRuns) > 20_000 || !utf8.ValidString(draw.Characters) ||
		draw.ParagraphSpacing != 0 || draw.ParagraphIndent != 0 && strings.Contains(draw.Characters, "\n") {
		return false
	}
	var start int
	for _, run := range draw.TextRuns {
		if run.End <= start || run.End > len(draw.Characters) ||
			run.End < len(draw.Characters) && !utf8.RuneStart(draw.Characters[run.End]) ||
			len(run.FontFamily) == 0 || len(run.FontFamily) >= 1024 || len(run.NamedPostScript) > 255 || !utf8.ValidString(run.NamedPostScript) ||
			!(run.FontSize > 0 && run.FontSize <= 2048) || !length(run.LineHeight) ||
			!finite(run.LetterSpacing) || math.Abs(float64(run.LetterSpacing)) > 10_000_000 ||
			run.FontWeight == 0 || run.FontWeight > 1000 || !validFontFeatures(run.FontFeatures) || !validFontAxes(run.FontAxes) {
			return false
		}
		start = run.End
	}
	return start == len(draw.Characters)
}

func validEffect(draw Draw) bool {
	effect := draw.Effect
	if effect == nil || draw.Op == ShadowShape && effect.Mode != EffectDrop && effect.Mode != EffectInner ||
		draw.Op == BeginEffectGroup && (effect.Mode < EffectDrop || effect.Mode > EffectTint || effect.Mode == EffectInner) {
		return false
	}
	for _, value := range effect.Color {
		if !finite(value) || value < 0 || value > 1 {
			return false
		}
	}
	for _, value := range [...]float32{effect.X, effect.Y, effect.Spread} {
		if !finite(value) || math.Abs(float64(value)) > 8192 {
			return false
		}
	}
	return length(effect.Outset) && length(effect.Inset) && finite(effect.Sigma) && effect.Sigma >= 0 && effect.Sigma <= 4096
}

func layerBytes(frame Frame, draw Draw) int64 {
	switch draw.Op {
	case BeginOpacityGroup:
		return int64(frame.Width) * int64(frame.Height) * 4
	case BeginEffectGroup, BackdropBlur:
		// 保存图层的反向滤镜范围可能超出视口，按当前变换计入边距。
		effect, m := draw.Effect, draw.Transform
		pad := 3*float64(effect.Sigma) + math.Abs(float64(effect.Spread))
		x := math.Abs(float64(m[0]))*pad + math.Abs(float64(m[1]))*pad
		y := math.Abs(float64(m[3]))*pad + math.Abs(float64(m[4]))*pad
		w, h := float64(frame.Width)+2*x, float64(frame.Height)+2*y
		return int64(min(w*h*4, 128<<20+1))
	default:
		return 0
	}
}

func validStroke(draw Draw) bool {
	if draw.StrokeSides != nil {
		if draw.Op != Rectangle {
			return false
		}
		for _, weight := range draw.StrokeSides {
			if !length(weight) {
				return false
			}
		}
	}
	for _, radius := range draw.StrokeRadii {
		if !length(radius) {
			return false
		}
	}
	if draw.FittedLine && (draw.Op != Path || len(draw.Encoded) != 0 || draw.StrokeWidth == 0) {
		return false
	}
	if len(draw.StrokeDashes) == 0 {
		return true
	}
	if len(draw.StrokeDashes) > 65_536 || len(draw.StrokeDashes)%2 != 0 ||
		draw.StrokeWidth == 0 && draw.StrokeSides == nil ||
		draw.Op != Rectangle && draw.Op != Ellipse && draw.Op != Path {
		return false
	}
	var period float64
	for _, interval := range draw.StrokeDashes {
		if !finite(interval) || interval < 0 {
			return false
		}
		period += float64(interval)
	}
	return period > 0 && period <= math.MaxFloat32
}

func validFontFeatures(features []FontFeature) bool {
	if len(features) > 256 {
		return false
	}
	for _, feature := range features {
		if len(feature.Tag) != 4 {
			return false
		}
		for i := range len(feature.Tag) {
			c := feature.Tag[i]
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
				return false
			}
		}
	}
	return true
}

func (f FlexFrame) validate(items []FlexItem) error {
	// Yoga 以 NaN 表示未指定的行间距，和原稿在浏览器中的 setGap 参数一致。
	validCrossGap := length(f.CrossGap) || math.IsNaN(float64(f.CrossGap))
	if f.Direction != Row && f.Direction != Column || len(items) > 200_000 ||
		!length(f.Width) || !length(f.Height) || !length(f.Gap) || !validCrossGap || !f.Limits.valid() {
		return errors.New("FIG 自动布局容器参数无效")
	}
	for _, value := range f.Padding {
		if !length(value) {
			return errors.New("FIG 自动布局内边距无效")
		}
	}
	switch f.Justify {
	case "", "MIN", "CENTER", "MAX", "SPACE_BETWEEN", "SPACE_EVENLY":
	default:
		return errors.New("FIG 自动布局主轴对齐无效")
	}
	switch f.Align {
	case "", "AUTO", "MIN", "CENTER", "MAX", "STRETCH", "BASELINE":
	default:
		return errors.New("FIG 自动布局交叉轴对齐无效")
	}
	for _, item := range items {
		if !length(item.Width) || !length(item.Height) || !length(item.Grow) ||
			!finite(item.AspectRatio) || item.AspectRatio < 0 || !item.Limits.valid() {
			return errors.New("FIG 自动布局子项无效")
		}
		switch item.AlignSelf {
		case "", "INHERIT", "AUTO", "MIN", "CENTER", "MAX", "STRETCH", "BASELINE":
		default:
			return errors.New("FIG 自动布局子项对齐无效")
		}
	}
	return nil
}

func (l FlexLimits) valid() bool {
	for _, limit := range []*float32{l.MinWidth, l.MinHeight, l.MaxWidth, l.MaxHeight} {
		if limit != nil && (!finite(*limit) || *limit < 0) {
			return false
		}
	}
	return true
}

func length(value float32) bool {
	return finite(value) && value >= 0 && value <= 10_000_000
}

func finite(value float32) bool {
	return !math.IsNaN(float64(value)) && !math.IsInf(float64(value), 0)
}

// ParagraphMetrics 记录列表段落的尺寸、逐行度量和截断状态。
type ParagraphMetrics struct {
	Width, Height, DigitAdvance float32
	Lines                       []ParagraphLine
	Truncated                   bool
}

// ParagraphLine 记录实际排版的基线和字形位置，以及按字样式计算的行框。
type ParagraphLine struct {
	Start, End                     int // UTF-8 字节偏移，不含首行缩进占位符
	Left, Width, Baseline, Descent float32
	BoxHeight, BoxAscent           float32
	GlyphX, GlyphY                 float32
	HasGlyph                       bool
}

// FontAxis 是传给段落整形器的 OpenType 设计坐标。
type FontAxis struct {
	Tag   uint32
	Value float32
}

func validFontAxes(axes []FontAxis) bool {
	if len(axes) > 64 {
		return false
	}
	for _, axis := range axes {
		if axis.Tag == 0 || math.IsNaN(float64(axis.Value)) || math.IsInf(float64(axis.Value), 0) {
			return false
		}
	}
	return true
}
