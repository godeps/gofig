// Package raster implements a bounded, CGO-free raster backend for basic
// GoFIG previews. Unsupported native drawing features fail explicitly.
// The backend is not a pixel-identical replacement for Skia.
package raster

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"math"
	"reflect"
	"strings"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/render"
	"github.com/godeps/gofig/render/fontfallback"
	"github.com/godeps/gofig/render/textlayout"
	"github.com/godeps/gofig/render/textshape"
	"golang.org/x/image/vector"
	_ "golang.org/x/image/webp"
)

// ErrUnsupported identifies a drawing feature outside the pure backend.
var ErrUnsupported = errors.New("gofig raster renderer: unsupported drawing")

// Renderer reuses the provided immutable font catalog. A nil catalog is
// accepted for frames without text. No fonts are installed or fetched.
type Renderer struct {
	Fonts *fontfallback.Catalog
	// Shaping enables OpenType text shaping and supported rich text.
	Shaping *textshape.Catalog
	// PixelSnap permits explicitly approximate preview geometry for axis-aligned
	// fractional rectangles, bitmaps and text. The document is not mutated.
	PixelSnap bool
}

var _ render.PNGBackend = (*Renderer)(nil)

func ink(argb uint32) color.NRGBA {
	return color.NRGBA{R: uint8(argb >> 16), G: uint8(argb >> 8), B: uint8(argb), A: uint8(argb >> 24)}
}

func rect(d render.Draw) (image.Rectangle, error) { return geometryRect(d, false) }

func geometryRect(d render.Draw, snap bool) (image.Rectangle, error) {
	a := d.Transform
	if a[1] != 0 || a[3] != 0 || a[0] <= 0 || a[4] <= 0 {
		return image.Rectangle{}, ErrUnsupported
	}
	x, y := float64(a[2]), float64(a[5])
	x2, y2 := x+float64(d.Width)*float64(a[0]), y+float64(d.Height)*float64(a[4])
	for _, v := range []float64{x, y, x2, y2} {
		if math.Abs(v) > 1<<24 || (!snap && v != math.Trunc(v)) {
			return image.Rectangle{}, ErrUnsupported
		}
	}
	if snap {
		return image.Rect(int(math.Round(x)), int(math.Round(y)), int(math.Round(x))+int(math.Round(x2-x)), int(math.Round(y))+int(math.Round(y2-y))), nil
	}
	return image.Rect(int(x), int(y), int(x2), int(y2)), nil
}

// admit is an allowlist. A new Draw field is rejected unless its zero value
// is present or its semantics have explicitly been reviewed here.
func admit(d render.Draw) error { return admitWithShaping(d, false) }
func admitWithShaping(d render.Draw, shape bool) error {
	check := d
	check.Op = 0
	check.Transform = [6]float32{}
	check.Width = 0
	check.Height = 0
	check.ARGB = 0
	// These flags describe silhouette capture for effects, which this
	// backend does not admit. They do not change ordinary source-over paint.
	check.CastsShadow = false
	check.OpaquePaint = false
	check.ShadowStroke = false
	if d.Gradient != nil {
		if d.Op != render.Rectangle && d.Op != render.Ellipse && d.Op != render.Path || d.StrokeWidth != 0 ||
			d.Gradient.Kind != render.GradientLinear && d.Gradient.Kind != render.GradientRadial {
			return ErrUnsupported
		}
		if _, e := render.GradientToWorld(d); e != nil {
			return fmt.Errorf("%w: %v", ErrUnsupported, e)
		}
		check.Gradient = nil
	}
	if d.StrokeWidth != 0 {
		if _, e := render.RectStrokeOutline(d); e != nil {
			return ErrUnsupported
		}
		check.StrokeWidth = 0
		check.StrokeAlign = ""
		check.StrokeJoin = ""
		check.StrokeCap = ""
		check.StrokeRadii = [4]float32{}
		check.StrokeDashes = nil
	}
	switch d.Op {
	case render.Rectangle:
		check.Radius = 0
		// Integer-aligned solid rectangles already have hard coverage.
		if d.Radius == 0 {
			check.HardCoverage = false
		}
	case render.Ellipse, render.BeginClip:
	case render.BeginOpacityGroup:
		// Only full unbounded normal-opacity groups; masks and bounded
		// native group transforms must be evaluated by another backend.
		if d.Transform != ([6]float32{}) || d.Width != 0 || d.Height != 0 {
			return ErrUnsupported
		}
	case render.EndGroup:
		if d.Transform != [6]float32{} || d.Width != 0 || d.Height != 0 || d.ARGB != 0 {
			return ErrUnsupported
		}
	case render.Image:
		if d.ImageFit == render.ImageTile || d.ARGB>>24 != 255 {
			return ErrUnsupported
		}
		check.Encoded = nil
		check.ImageFit = 0
		check.ImageCrop = nil
	case render.Path:
		check.Encoded = nil
	case render.Text:
		if shape {
			// Text shaping validates every admitted typography field and
			// rejects unsupported semantics before publishing a PNG.
			check.Characters = ""
			check.FontFamily = ""
			check.NamedPostScript = ""
			check.FontSize = 0
			check.FontWeight = 0
			check.FontItalic = false
			check.TextAlign = ""
			check.TextValign = ""
			check.Decoration = ""
			check.DecorationPaint = render.DecorationPaint{}
			check.TextRTL = false
			check.TextRuns = nil
			check.FontAxes = nil
			check.FontFeatures = nil
			check.LineHeight = 0
			check.LetterSpacing = 0
			check.ParagraphSpacing = 0
			check.MaxLines = 0
			check.DetachedOpticalSize = false
			break
		}
		if d.FontWeight != 0 && (d.FontWeight < 100 || d.FontWeight > 900) || d.FontSize < 8 || d.FontSize > 130 ||
			d.TextAlign != "" && d.TextAlign != "LEFT" || d.TextValign != "" && d.TextValign != "TOP" ||
			d.Decoration != "" && d.Decoration != "NONE" || d.MaxLines < 0 {
			return ErrUnsupported
		}
		// The native model often includes an empty decoration description
		// and a default black value, neither is active without decoration.
		if d.DecorationPaint.Style != "" && d.DecorationPaint.Style != "NONE" ||
			d.DecorationPaint.HasColor || d.DecorationPaint.HasThickness ||
			d.DecorationPaint.HasOffset || d.DecorationPaint.Continuous ||
			d.DecorationPaint.Thickness != 0 || d.DecorationPaint.Offset != 0 {
			return ErrUnsupported
		}
		check.DecorationPaint = render.DecorationPaint{}
		check.Characters = ""
		check.FontFamily = ""
		check.FontSize = 0
		check.FontWeight = 0
		check.FontItalic = false
		check.TextAlign = ""
		check.TextValign = ""
		check.Decoration = ""
		check.MaxLines = 0
	default:
		return ErrUnsupported
	}
	if !reflect.ValueOf(&check).Elem().IsZero() {
		return ErrUnsupported
	}
	return nil
}

// PNG validates and rasterizes an axis-aligned preview. Clip rectangles,
// uniform rounded rectangles/ellipses, opacity groups, nonzero paths, opaque image placement and
// simple left/top regular text are admitted. No effect or blend fallback
// is performed. Geometry must be integer-aligned except vector paths.
func (r *Renderer) PNG(ctx context.Context, f render.Frame) ([]byte, error) {
	dst, err := r.Raster(ctx, f)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err = png.Encode(&out, dst); err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// Raster returns a new RGBA image. Per-call decoded assets are reused and
// limited by a total pixel budget; there is no unbounded global cache.
func (r *Renderer) Raster(ctx context.Context, f render.Frame) (*image.RGBA, error) {
	if err := f.Validate(ctx); err != nil {
		return nil, err
	}
	for i, d := range f.Draws {
		if err := admitFrameDraw(d, r != nil && r.Shaping != nil); err != nil {
			return nil, fmt.Errorf("draw %d (op %d): %w", i, d.Op, err)
		}
	}
	return r.rasterRegion(ctx, f, image.Rect(0, 0, f.Width, f.Height))
}

// rasterRegion preserves world coordinates for validated draws and clips
// all intermediate layers to the supplied sampling region.
func (r *Renderer) rasterRegion(ctx context.Context, f render.Frame, region image.Rectangle) (*image.RGBA, error) {
	dst := image.NewRGBA(region)
	draw.Draw(dst, dst.Bounds(), image.NewUniform(ink(f.BackgroundARGB)), image.Point{}, draw.Src)
	type state struct {
		canvas     *image.RGBA
		clip       image.Rectangle
		groupAlpha uint8
		opacity    bool
		group      render.Draw
		mask       *image.RGBA
	}
	stack := []state{{canvas: dst, clip: dst.Bounds()}}
	var layerPixels int64
	images := map[[32]byte]image.Image{}
	var pixels int64
	var gradientPixels int64
	for i, d := range f.Draws {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		current := stack[len(stack)-1]
		clip := current.clip
		target := current.canvas
		fail := func(err error) (*image.RGBA, error) { return nil, fmt.Errorf("draw %d (op %d): %w", i, d.Op, err) }
		if d.StrokeWidth > 0 {
			commands, e := render.RectStrokeOutline(d)
			if e != nil {
				return fail(e)
			}
			d.Op, d.Encoded = render.Path, commands
			d.StrokeWidth, d.Radius = 0, 0
			d.StrokeAlign, d.StrokeJoin, d.StrokeCap = "", "", ""
		}
		if d.Op == render.BeginClip && complexClip(d) {
			region, err := clipBounds(ctx, clip, d)
			if err != nil {
				return fail(err)
			}
			if layerPixels+2*area(region) > 32<<20 {
				return fail(errors.New("clip layer budget exceeded"))
			}
			layerPixels += 2 * area(region)
			mask := image.NewRGBA(region)
			if err := silhouette(ctx, mask, d); err != nil {
				return fail(err)
			}
			copyLayer := image.NewRGBA(region)
			draw.Draw(copyLayer, region, target, region.Min, draw.Src)
			stack = append(stack, state{canvas: copyLayer, clip: region, mask: mask, group: d})
			continue
		}
		switch d.Op {
		case render.BeginEffectGroup:
			if layerPixels+2*area(clip) > 32<<20 {
				return fail(errors.New("effect layer budget exceeded"))
			}
			layerPixels += area(clip)
			stack = append(stack, state{canvas: image.NewRGBA(clip), clip: clip, group: d})
			continue
		case render.ShadowShape:
			if err := shadow(ctx, target, clip, d, layerPixels); err != nil {
				return fail(err)
			}
			continue
		case render.Ellipse:
			if d.Transform[1] != 0 || d.Transform[3] != 0 || d.Arc != nil {
				d.Encoded = outline(d, true)
				if err := path(ctx, target, clip, d, &gradientPixels); err != nil {
					return fail(err)
				}
				continue
			}
		case render.Rectangle:
			if d.IndependentCorners {
				d.Encoded = outline(d, false)
				if err := path(ctx, target, clip, d, &gradientPixels); err != nil {
					return fail(err)
				}
				continue
			}
		case render.EndGroup:
			stack = stack[:len(stack)-1]
			if current.mask != nil || current.group.Op == render.BeginEffectGroup {
				parent := stack[len(stack)-1]
				if err := finishLayer(ctx, parent.canvas, current.canvas, current.mask, current.group); err != nil {
					return fail(err)
				}
				layerPixels -= area(current.clip)
				if current.mask != nil {
					layerPixels -= area(current.clip)
				}
			} else if current.opacity {
				parent := stack[len(stack)-1]
				if !current.clip.Empty() {
					draw.DrawMask(parent.canvas, current.clip, current.canvas, current.clip.Min, image.NewUniform(color.Alpha{A: current.groupAlpha}), image.Point{}, draw.Over)
				}
				layerPixels -= int64(current.clip.Dx()) * int64(current.clip.Dy())
			}
			continue
		case render.BeginOpacityGroup:
			count := int64(clip.Dx()) * int64(clip.Dy())
			if layerPixels+count > 32<<20 {
				return fail(errors.New("opacity group pixel budget exceeded"))
			}
			layerPixels += count
			stack = append(stack, state{canvas: image.NewRGBA(clip), clip: clip, opacity: true, groupAlpha: uint8(d.ARGB >> 24)})
			continue
		case render.Path:
			if !clip.Empty() {
				if err := path(ctx, target, clip, d, &gradientPixels); err != nil {
					return fail(err)
				}
			}
			continue
		}
		box, err := geometryRect(d, r != nil && r.PixelSnap)
		if err != nil {
			return fail(err)
		}
		visible := box.Intersect(clip)
		if d.Op == render.BeginClip {
			stack = append(stack, state{canvas: target, clip: visible})
			continue
		}
		if visible.Empty() {
			continue
		}
		switch d.Op {
		case render.Rectangle:
			source, e := gradientSource(ctx, d, visible, &gradientPixels)
			if e != nil {
				return fail(e)
			}
			if d.Radius == 0 {
				draw.Draw(target, visible, source, visible.Min, draw.Over)
			} else {
				rounded(target, visible, box, float32(d.Radius*d.Transform[0]), float32(d.Radius*d.Transform[4]), source)
			}
		case render.Ellipse:
			source, e := gradientSource(ctx, d, visible, &gradientPixels)
			if e != nil {
				return fail(e)
			}
			rounded(target, visible, box, float32(box.Dx())/2, float32(box.Dy())/2, source)
		case render.Image:
			key := sha256.Sum256(d.Encoded)
			src, ok := images[key]
			if !ok {
				cfg, _, err := image.DecodeConfig(bytes.NewReader(d.Encoded))
				if err != nil {
					return fail(err)
				}
				count := int64(cfg.Width) * int64(cfg.Height)
				if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 8192 || cfg.Height > 8192 || count > 16<<20 || pixels+count > 32<<20 {
					return fail(errors.New("decoded image budget exceeded"))
				}
				src, _, err = image.Decode(bytes.NewReader(d.Encoded))
				if err != nil {
					return fail(err)
				}
				images[key] = src
				pixels += count
			}
			if err := render.DrawImagePlacement(target.SubImage(clip).(*image.RGBA), box, src, d); err != nil {
				return fail(err)
			}
		case render.Text:
			if strings.TrimSpace(d.Characters) == "" {
				continue
			}
			if err := r.text(ctx, target, visible, box, d); err != nil {
				return fail(err)
			}
		}
	}
	return dst, ctx.Err()
}

// rounded approximates quarter-ellipses with standard cubic Beziers.
// Raster storage is bounded to the visible rectangle, not the whole frame.
func rounded(dst *image.RGBA, visible, box image.Rectangle, rx, ry float32, source image.Image) {
	rx = min(rx, float32(box.Dx())/2)
	ry = min(ry, float32(box.Dy())/2)
	if rx <= 0 || ry <= 0 {
		draw.Draw(dst, visible, source, visible.Min, draw.Over)
		return
	}
	x, y := float32(box.Min.X-visible.Min.X), float32(box.Min.Y-visible.Min.Y)
	r, b := x+float32(box.Dx()), y+float32(box.Dy())
	const k float32 = 0.55228475
	v := vector.NewRasterizer(visible.Dx(), visible.Dy())
	v.MoveTo(x+rx, y)
	v.LineTo(r-rx, y)
	v.CubeTo(r-rx+k*rx, y, r, y+ry-k*ry, r, y+ry)
	v.LineTo(r, b-ry)
	v.CubeTo(r, b-ry+k*ry, r-rx+k*rx, b, r-rx, b)
	v.LineTo(x+rx, b)
	v.CubeTo(x+rx-k*rx, b, x, b-ry+k*ry, x, b-ry)
	v.LineTo(x, y+ry)
	v.CubeTo(x, y+ry-k*ry, x+rx-k*rx, y, x+rx, y)
	v.ClosePath()
	v.Draw(dst, visible, source, visible.Min)
}

func (r *Renderer) text(ctx context.Context, dst *image.RGBA, visible, box image.Rectangle, d render.Draw) error {
	if r != nil && r.Shaping != nil {
		if d.Transform[0] != d.Transform[4] {
			return ErrUnsupported
		}
		p, err := r.Shaping.Layout(ctx, d, box.Dx(), box.Dy(), d.Transform[0])
		if err != nil {
			return err
		}
		return p.Paint(ctx, dst.SubImage(visible).(*image.RGBA), box.Min)
	}
	if r == nil || r.Fonts == nil {
		return errors.New("font catalog required")
	}
	if d.Transform[0] != d.Transform[4] {
		return ErrUnsupported
	}
	size := float64(d.FontSize) * float64(d.Transform[0])
	spec := textlayout.Constraints{Text: d.Characters, FontFamily: d.FontFamily, FontWeight: d.FontWeight, FontItalic: d.FontItalic, FontSize: size, MinFontSize: size, Width: box.Dx(), Height: box.Dy(), MaxLines: int(d.MaxLines), Policy: textlayout.WrapOnly}
	fit, err := textlayout.Layout(r.Fonts, spec)
	if err != nil {
		return err
	}
	// Shared layout/paint retains the original baseline through clipping.
	return textlayout.Paint(dst.SubImage(visible).(*image.RGBA), r.Fonts, spec, box, ink(d.ARGB), fit)
}

func path(ctx context.Context, dst *image.RGBA, clip image.Rectangle, d render.Draw, budget *int64) error {
	cmds, err := codec.TransformPath(ctx, d.Encoded, d.Transform)
	if err != nil {
		return err
	}
	if len(cmds) == 0 || len(cmds) > 64<<10 {
		return ErrUnsupported
	}
	bounds, ok, e := codec.PathCoordinateBounds(ctx, cmds)
	if e != nil {
		return e
	}
	if !ok {
		return nil
	}
	for _, v := range bounds {
		if math.Abs(v) > 1<<24 {
			return ErrUnsupported
		}
	}
	clip = clip.Intersect(image.Rect(int(math.Floor(bounds[0])), int(math.Floor(bounds[1])), int(math.Ceil(bounds[2])), int(math.Ceil(bounds[3]))))
	if clip.Empty() {
		return nil
	}
	v := vector.NewRasterizer(clip.Dx(), clip.Dy())
	for len(cmds) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		kind := cmds[0]
		cmds = cmds[1:]
		n := 0
		switch kind {
		case 0:
		case 1, 2:
			n = 2
		case 3:
			n = 4
		case 4:
			n = 6
		default:
			return ErrUnsupported
		}
		if len(cmds) < n*4 {
			return errors.New("truncated vector command")
		}
		var p [6]float32
		for i := range n {
			p[i] = math.Float32frombits(binary.LittleEndian.Uint32(cmds[i*4:]))
			if math.IsNaN(float64(p[i])) || math.IsInf(float64(p[i]), 0) || math.Abs(float64(p[i])) > 1<<24 {
				return ErrUnsupported
			}
			if i%2 == 0 {
				p[i] -= float32(clip.Min.X)
			} else {
				p[i] -= float32(clip.Min.Y)
			}
		}
		cmds = cmds[n*4:]
		switch kind {
		case 0:
			v.ClosePath()
		case 1:
			v.MoveTo(p[0], p[1])
		case 2:
			v.LineTo(p[0], p[1])
		case 3:
			v.QuadTo(p[0], p[1], p[2], p[3])
		case 4:
			v.CubeTo(p[0], p[1], p[2], p[3], p[4], p[5])
		}
	}
	source, e := gradientSource(ctx, d, clip, budget)
	if e != nil {
		return e
	}
	v.Draw(dst, clip, source, clip.Min)
	return nil
}
