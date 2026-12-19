package raster

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"image"
	"image/png"
	"math"

	"github.com/godeps/gofig/render"
	"github.com/godeps/gofig/render/fontfallback"
	"github.com/godeps/gofig/render/textshape"
)

// TileUpdate contains independent PNG source-replacement rectangles. The
// caller retains the previous canvas and applies every tile in the update.
// Full replaces the complete canvas; no tiles means unchanged pixels.
type TileUpdate struct {
	Width, Height int
	Full          bool
	Tiles         []render.Patch
}

// TileSession retains only immutable draw keys, not an unbounded raster or
// document cache. Calls and edits to its renderer must be serial. A dropped
// update requires Reset. The restricted fast path supports flat integer
// rectangles, axis-aligned images, regular text, rectangular clips and
// normal opacity groups; unsupported scenes redraw.
type TileSession struct {
	renderer      *Renderer
	size          int
	width, height int
	background    uint32
	fonts         *fontfallback.Catalog
	shaping       *textshape.Catalog
	pixelSnap     bool
	previous      []tileKey
	valid         bool
}

type tileKey struct {
	op                 render.Operation
	effect             render.Effect
	halo               int
	bounds             image.Rectangle
	transform          [6]float32
	width, height      float32
	argb               uint32
	imageHash          [32]byte
	imageFit           render.ImageFit
	crop               [6]float32
	hasCrop            bool
	characters, family string
	fontSize           float32
	fontWeight         uint16
	fontItalic         bool
	maxLines           int32
	textHash           [32]byte
	gradientHash       [32]byte
}

func NewTileSession(renderer *Renderer, tileSize int) (*TileSession, error) {
	if renderer == nil || tileSize < 64 || tileSize > 1024 || tileSize&(tileSize-1) != 0 {
		return nil, errors.New("invalid raster tile renderer or tile size")
	}
	return &TileSession{renderer: renderer, size: tileSize}, nil
}
func (s *TileSession) Reset() {
	s.previous = nil
	s.valid = false
	s.fonts = nil
	s.shaping = nil
	s.width = 0
	s.height = 0
}

type byteSpan struct {
	start *byte
	size  int
}

func tileKeys(ctx context.Context, f render.Frame, shaping bool) ([]tileKey, bool, error) {
	if len(f.Draws) > 20000 {
		return nil, false, nil
	}
	keys := make([]tileKey, 0, len(f.Draws))
	hashes := map[byteSpan][32]byte{}
	textBytes := 0
	var imagePixels int64
	validatedImages := map[[32]byte]bool{}
	canvas := image.Rect(0, 0, f.Width, f.Height)
	type group struct {
		begin        int
		clip, bounds image.Rectangle
		pixels       int64
	}
	stack := []group{{begin: -1, clip: canvas}}
	var layerPixels, gradientPixels int64
	for _, d := range f.Draws {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		if d.Op == render.BeginEffectGroup {
			if admitFrameDraw(d, shaping) != nil {
				return nil, false, nil
			}
		} else if err := admitWithShaping(d, shaping); err != nil {
			return nil, false, nil
		}
		// Integer rectangles, clipping and isolated normal-opacity
		// compositing have pixel-local semantics. Other vector/paint
		// operations retain full rendering.
		current := &stack[len(stack)-1]
		if d.Op == render.EndGroup {
			if len(stack) == 1 {
				return nil, false, nil
			}
			g := *current
			stack = stack[:len(stack)-1]
			layerPixels -= g.pixels
			keys[g.begin].bounds = g.bounds
			keys = append(keys, tileKey{op: d.Op, bounds: g.bounds})
			parent := &stack[len(stack)-1]
			parent.bounds = parent.bounds.Union(g.bounds)
			continue
		}
		if d.Op == render.BeginEffectGroup {
			// Each of three box passes samples at most ceil(sigma) pixels.
			t := d.Transform
			sigma := float64(d.Effect.Sigma) * max(math.Hypot(float64(t[0]), float64(t[1])), math.Hypot(float64(t[3]), float64(t[4])))
			if sigma > 64 {
				return nil, false, nil
			}
			halo := 3 * int(math.Ceil(sigma))
			if d.Effect.Mode == render.EffectDrop {
				shift := offset(d)
				if shift.X < -256 || shift.X > 256 || shift.Y < -256 || shift.Y > 256 {
					return nil, false, nil
				}
				halo += max(shift.X, -shift.X, shift.Y, -shift.Y)
			}
			pixels := 2 * area(current.clip)
			if layerPixels+pixels > 32<<20 {
				return nil, false, nil
			}
			layerPixels += pixels
			stack = append(stack, group{begin: len(keys), clip: current.clip, pixels: pixels})
			keys = append(keys, tileKey{op: d.Op, transform: t, effect: *d.Effect, halo: halo})
			continue
		}
		if d.Op == render.BeginOpacityGroup || d.Op == render.BeginClip {
			clip := current.clip
			var pixels int64
			if d.Op == render.BeginClip {
				b, err := rect(d)
				if err != nil {
					return nil, false, nil
				}
				clip = clip.Intersect(b)
			} else {
				pixels = int64(clip.Dx()) * int64(clip.Dy())
				if layerPixels+pixels > 32<<20 {
					return nil, false, errors.New("opacity group pixel budget exceeded")
				}
				layerPixels += pixels
			}
			stack = append(stack, group{begin: len(keys), clip: clip, pixels: pixels})
			keys = append(keys, tileKey{op: d.Op, transform: d.Transform, width: d.Width, height: d.Height, argb: d.ARGB})
			continue
		}
		if d.Op != render.Rectangle && d.Op != render.Image && d.Op != render.Text || d.Radius != 0 || d.StrokeWidth != 0 {
			return nil, false, nil
		}
		b, e := rect(d)
		if e != nil {
			return nil, false, nil
		}

		for _, n := range []int{b.Min.X, b.Min.Y, b.Max.X, b.Max.Y} {
			if math.Abs(float64(n)) > 1<<20 {
				return nil, false, nil
			}
		}
		b = b.Intersect(current.clip)
		current.bounds = current.bounds.Union(b)
		k := tileKey{op: d.Op, bounds: b, transform: d.Transform, width: d.Width, height: d.Height, argb: d.ARGB}
		if d.Gradient != nil {
			if d.Op != render.Rectangle || d.Transform[1] != 0 || d.Transform[3] != 0 ||
				d.Transform[2] != float32(math.Trunc(float64(d.Transform[2]))) ||
				d.Transform[5] != float32(math.Trunc(float64(d.Transform[5]))) {
				return nil, false, nil
			}
			gradientPixels += int64(b.Dx()) * int64(b.Dy())
			if gradientPixels > 64<<20 {
				return nil, false, nil
			}
			raw, err := json.Marshal(d.Gradient, json.Deterministic(true))
			if err != nil {
				return nil, false, err
			}
			k.gradientHash = sha256.Sum256(raw)
		}
		switch d.Op {
		case render.Image:
			if len(d.Encoded) == 0 {
				return nil, false, nil
			}
			span := byteSpan{&d.Encoded[0], len(d.Encoded)}
			hash, ok := hashes[span]
			if !ok {
				hash = sha256.Sum256(d.Encoded)
				hashes[span] = hash
			}
			k.imageHash = hash
			if !b.Intersect(canvas).Empty() && !validatedImages[hash] {
				cfg, _, err := image.DecodeConfig(bytes.NewReader(d.Encoded))
				if err != nil {
					return nil, false, err
				}
				pixels := int64(cfg.Width) * int64(cfg.Height)
				if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 8192 || cfg.Height > 8192 || pixels > 16<<20 || imagePixels+pixels > 32<<20 {
					return nil, false, errors.New("decoded image budget exceeded")
				}
				imagePixels += pixels
				validatedImages[hash] = true
			}
			k.imageFit = d.ImageFit
			if d.ImageCrop != nil {
				k.hasCrop = true
				k.crop = *d.ImageCrop
			}
		case render.Text:
			if shaping {
				// Include all rich-text styles, feature and variation
				// arrays in the key. No borrowed mutable slice is retained.
				raw, err := json.Marshal(d, json.Deterministic(true))
				if err != nil {
					return nil, false, err
				}
				textBytes += len(raw)
				if textBytes > 4<<20 {
					return nil, false, nil
				}
				k.textHash = sha256.Sum256(raw)
			}
			textBytes += len(d.Characters) + len(d.FontFamily)
			if textBytes > 4<<20 {
				return nil, false, nil
			}
			k.characters = d.Characters
			k.family = d.FontFamily
			k.fontSize = d.FontSize
			k.fontWeight = d.FontWeight
			k.fontItalic = d.FontItalic
			k.maxLines = d.MaxLines
		}
		keys = append(keys, k)
	}
	if len(stack) != 1 {
		return nil, false, nil
	}
	return keys, true, nil
}

// Render returns a complete replacement for a first frame, size/font/
// background changes, unsupported complex drawing, or widely dirty frames.
// Otherwise it rasterizes only affected tiles and their intersecting draws.
// State is advanced only after the complete update has been encoded.
func (s *TileSession) Render(ctx context.Context, f render.Frame) (TileUpdate, error) {
	if s == nil || s.renderer == nil || s.size == 0 {
		return TileUpdate{}, errors.New("tile session required")
	}
	if err := f.Validate(ctx); err != nil {
		return TileUpdate{}, err
	}
	keys, eligible, err := tileKeys(ctx, f, s.renderer.Shaping != nil)
	if err != nil {
		return TileUpdate{}, err
	}
	result := TileUpdate{Width: f.Width, Height: f.Height}
	remember := func() {
		if !eligible {
			s.Reset()
			return
		}
		s.previous = keys
		s.width = f.Width
		s.height = f.Height
		s.background = f.BackgroundARGB
		s.fonts = s.renderer.Fonts
		s.shaping = s.renderer.Shaping
		s.pixelSnap = s.renderer.PixelSnap
		s.valid = true
	}
	canvas := image.Rect(0, 0, f.Width, f.Height)
	full := func() (TileUpdate, error) {
		png, err := s.renderer.PNG(ctx, f)
		if err != nil {
			return TileUpdate{}, err
		}
		remember()
		result.Full = true
		result.Tiles = []render.Patch{{Rect: canvas, PNG: png, Full: true, Draws: len(f.Draws)}}
		return result, nil
	}
	if !eligible || !s.valid || s.width != f.Width || s.height != f.Height || s.background != f.BackgroundARGB ||
		s.fonts != s.renderer.Fonts || s.shaping != s.renderer.Shaping || s.pixelSnap != s.renderer.PixelSnap || len(s.previous) != len(keys) {
		return full()
	}
	// Summing filter supports is conservative for both nested and
	// independent groups. Include the previous frame for moves and shrinkage.
	halo, oldHalo := 0, 0
	hasEffects := false
	for i, k := range keys {
		halo += k.halo
		oldHalo += s.previous[i].halo
		hasEffects = hasEffects || k.op == render.BeginEffectGroup
	}
	halo = max(halo, oldHalo)
	if halo > s.size {
		return full()
	}
	cols := (f.Width + s.size - 1) / s.size
	rows := (f.Height + s.size - 1) / s.size
	dirty := make([]bool, cols*rows)
	count := 0
	mark := func(b image.Rectangle) {
		if b.Empty() {
			return
		}
		b = b.Inset(-halo).Intersect(canvas)
		if b.Empty() {
			return
		}
		for y := b.Min.Y / s.size; y <= (b.Max.Y-1)/s.size; y++ {
			for x := b.Min.X / s.size; x <= (b.Max.X-1)/s.size; x++ {
				i := y*cols + x
				if !dirty[i] {
					dirty[i] = true
					count++
				}
			}
		}
	}
	for i, k := range keys {
		if err := ctx.Err(); err != nil {
			return TileUpdate{}, err
		}
		if k.op != s.previous[i].op {
			return full()
		}
		if k != s.previous[i] {
			mark(k.bounds)
			mark(s.previous[i].bounds)
		}
	}
	if count == 0 {
		remember()
		return result, nil
	}
	if count*2 > len(dirty) {
		return full()
	}
	for i, changed := range dirty {
		if !changed {
			continue
		}
		if err := ctx.Err(); err != nil {
			return TileUpdate{}, err
		}
		x, y := (i%cols)*s.size, (i/cols)*s.size
		region := image.Rect(x, y, min(x+s.size, f.Width), min(y+s.size, f.Height))
		if hasEffects {
			// Re-evaluate the dependency margin, publish only the tile interior.
			// Keep all group delimiters and absolute coordinates.
			sample := region.Inset(-halo).Intersect(canvas)
			sub := f
			sub.Draws = nil
			for j, k := range keys {
				switch k.op {
				case render.BeginClip, render.BeginOpacityGroup, render.BeginEffectGroup, render.EndGroup:
				default:
					if !k.bounds.Overlaps(sample) {
						continue
					}
				}
				sub.Draws = append(sub.Draws, f.Draws[j])
			}
			im, err := s.renderer.rasterRegion(ctx, sub, sample)
			if err != nil {
				return TileUpdate{}, err
			}
			var out bytes.Buffer
			if err := png.Encode(&out, im.SubImage(region)); err != nil {
				return TileUpdate{}, err
			}
			result.Tiles = append(result.Tiles, render.Patch{Rect: region, PNG: out.Bytes(), Draws: len(sub.Draws)})
			continue
		}
		tile := render.Frame{Width: region.Dx(), Height: region.Dy(), BackgroundARGB: f.BackgroundARGB}
		for j, k := range keys {
			group := k.op == render.BeginClip || k.op == render.BeginOpacityGroup || k.op == render.EndGroup
			if !group && k.bounds.Intersect(region).Empty() {
				continue
			}
			d := f.Draws[j]
			// Keep delimiters even for empty subgroups, so opacity and
			// clipping are balanced. Unbounded opacity and end markers
			// do not accept a translation.
			if d.Op != render.BeginOpacityGroup && d.Op != render.EndGroup {
				d.Transform[2] -= float32(region.Min.X)
				d.Transform[5] -= float32(region.Min.Y)
			}
			tile.Draws = append(tile.Draws, d)
		}

		png, err := s.renderer.PNG(ctx, tile)
		if err != nil {
			return TileUpdate{}, err
		}
		result.Tiles = append(result.Tiles, render.Patch{Rect: region, PNG: png, Draws: len(tile.Draws)})
	}
	if err := ctx.Err(); err != nil {
		return TileUpdate{}, err
	}
	remember()
	return result, nil
}
