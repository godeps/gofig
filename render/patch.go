package render

import (
	"context"
	"errors"
	"image"
	"math"
)

// Patch describes a replacement rectangle in the caller's retained canvas.
// PNG contains the entire rectangle, including its background and alpha.
// Apply it using replacement (Src), never source-over. Unchanged patches
// have no payload. A Full patch replaces the complete canvas.
type Patch struct {
	Rect      image.Rectangle
	PNG       []byte
	Full      bool
	Unchanged bool
	Draws     int
}

// PatchSession performs conservative dirty-region rendering for a bounded
// flat opaque integer-aligned rectangle display list. Complex scenes always use a full redraw.
// It owns no native surface and retains only simple immutable draw keys;
// callers retain and update the destination canvas. Calls must be serial.
type PatchSession struct {
	renderer      *Renderer
	previous      []plainShape
	width, height int
	background    uint32
}

const maxPatchDraws = 20000

type plainShape struct {
	op            Operation
	x, y, w, h, r int
	color         uint32
	hard          bool
}

// NewPatchSession creates an opt-in incremental patch producer.
func NewPatchSession(renderer *Renderer) *PatchSession { return &PatchSession{renderer: renderer} }

// Reset invalidates the previous frame, for example after a lost patch.
func (s *PatchSession) Reset() { s.previous = nil; s.width = 0; s.height = 0; s.background = 0 }

func exactPixel(v float32) (int, bool) {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v < -(1<<20) || v > 1<<20 {
		return 0, false
	}
	n := int(v)
	return n, float32(n) == v
}

func plainKey(d Draw) (plainShape, bool) {
	if d.Op != Rectangle || d.ARGB>>24 != 255 {
		return plainShape{}, false
	}
	if d.Transform[0] != 1 || d.Transform[1] != 0 || d.Transform[3] != 0 || d.Transform[4] != 1 {
		return plainShape{}, false
	}
	x, xok := exactPixel(d.Transform[2])
	y, yok := exactPixel(d.Transform[5])
	w, wok := exactPixel(d.Width)
	h, hok := exactPixel(d.Height)
	r, rok := exactPixel(d.Radius)
	if !xok || !yok || !wok || !hok || !rok || w < 0 || h < 0 || r != 0 {
		return plainShape{}, false
	}
	// Strict whitelist. In particular, no masks, groups, strokes, patterns,
	// effects, textures, text, or non-normal blending. Shadow/opaque flags
	// are projection metadata and do not affect native plain-shape drawing.
	if d.Noise != nil ||
		d.Blend != 0 ||
		d.MaskLayer != 0 ||
		d.Arc != nil ||
		d.StrokeWidth != 0 ||
		d.StrokeAlign != "" ||
		d.StrokeCap != "" ||
		d.StrokeJoin != "" ||
		d.StrokeMiterLimit != nil ||
		d.StrokeDashes != nil ||
		d.StrokeSides != nil ||
		d.StrokeRadii != ([4]float32{}) ||
		d.FittedLine ||
		d.Encoded != nil ||
		d.PaintImage != nil ||
		d.ImageFit != 0 ||
		d.ImageOval ||
		d.ImageCrop != nil ||
		d.ImageTurn != 0 ||
		d.ImageScale != 0 ||
		d.Characters != "" ||
		d.TextRuns != nil ||
		d.LineOffsets != nil ||
		d.FontFamily != "" ||
		d.NamedPostScript != "" ||
		d.FontSize != 0 ||
		d.LineHeight != 0 ||
		d.LetterSpacing != 0 ||
		d.ParagraphSpacing != 0 ||
		d.ParagraphIndent != 0 ||
		d.FontWeight != 0 ||
		d.FontItalic ||
		d.FontFeatures != nil ||
		d.TextAlign != "" ||
		d.TextValign != "" ||
		d.TextRTL ||
		d.Decoration != "" ||
		d.DecorationPaint != (DecorationPaint{}) ||
		d.DecorationBounds != nil ||
		d.Truncate ||
		d.MaxLines != 0 ||
		d.Gradient != nil ||
		d.Pattern != nil ||
		d.EvenOdd ||
		d.ClipOutside ||
		d.ClipOval ||
		d.ShadowStroke ||
		d.Effect != nil ||
		d.FontAxes != nil ||
		d.DetachedOpticalSize ||
		d.ImageGrayscale ||
		d.ImageColorManaged ||
		d.CornerRadii != ([4]float32{}) ||
		d.IndependentCorners ||
		d.CornerSmoothing != 0 {
		return plainShape{}, false
	}
	return plainShape{op: d.Op, x: x, y: y, w: w, h: h, r: r, color: d.ARGB, hard: d.HardCoverage}, true
}
func (s plainShape) bounds() image.Rectangle {
	if s.w == 0 || s.h == 0 {
		return image.Rectangle{}
	}
	// Two device pixels conservatively cover antialiasing.
	return image.Rect(s.x-2, s.y-2, s.x+s.w+2, s.y+s.h+2)
}
func frameKeys(ctx context.Context, f Frame) ([]plainShape, bool, error) {
	if len(f.Draws) > maxPatchDraws || f.BackgroundARGB>>24 != 255 {
		return nil, false, nil
	}
	keys := make([]plainShape, len(f.Draws))
	for i, d := range f.Draws {
		if e := ctx.Err(); e != nil {
			return nil, false, e
		}
		key, ok := plainKey(d)
		if !ok {
			return nil, false, nil
		}
		keys[i] = key
	}
	return keys, true, nil
}

// Render returns a complete first frame, an exact dirty-region patch for
// supported shapes, or a safe full-frame fallback for other scenes. The
// complete input frame is validated before considering a partial redraw.
func (s *PatchSession) Render(ctx context.Context, f Frame) (Patch, error) {
	if s == nil || s.renderer == nil {
		return Patch{}, errors.New("patch session requires a renderer")
	}
	if e := f.validate(ctx); e != nil {
		return Patch{}, e
	}
	keys, eligible, e := frameKeys(ctx, f)
	if e != nil {
		return Patch{}, e
	}
	canvas := image.Rect(0, 0, f.Width, f.Height)
	commit := func() {
		s.width, s.height, s.background = f.Width, f.Height, f.BackgroundARGB
		if eligible {
			s.previous = keys
		} else {
			s.previous = nil
		}
	}
	full := func() (Patch, error) {
		data, e := s.renderer.PNG(ctx, f)
		if e != nil {
			return Patch{}, e
		}
		commit()
		return Patch{Rect: canvas, PNG: data, Full: true, Draws: len(f.Draws)}, nil
	}
	if !eligible || s.previous == nil || s.width != f.Width || s.height != f.Height || s.background != f.BackgroundARGB || len(keys) != len(s.previous) {
		return full()
	}
	dirty := image.Rectangle{}
	for i, k := range keys {
		if k == s.previous[i] {
			continue
		}
		dirty = dirty.Union(k.bounds()).Union(s.previous[i].bounds())
	}
	dirty = dirty.Intersect(canvas)
	if dirty.Empty() {
		commit()
		return Patch{Unchanged: true}, nil
	}
	if int64(dirty.Dx())*int64(dirty.Dy())*2 > int64(f.Width)*int64(f.Height) {
		return full()
	}
	patch := Frame{Width: dirty.Dx(), Height: dirty.Dy(), BackgroundARGB: f.BackgroundARGB}
	for i, k := range keys {
		if !k.bounds().Overlaps(dirty) {
			continue
		}
		d := f.Draws[i]
		d.Transform[2] -= float32(dirty.Min.X)
		d.Transform[5] -= float32(dirty.Min.Y)
		patch.Draws = append(patch.Draws, d)
	}
	data, e := s.renderer.PNG(ctx, patch)
	if e != nil {
		return Patch{}, e
	}
	commit()
	return Patch{Rect: dirty, PNG: data, Draws: len(patch.Draws)}, nil
}
