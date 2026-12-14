package design

import (
	"context"
	"errors"
	"math"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/render"
)

const PaintExtension = "gofig.paints/v1"

// Paint declares a literal, source-ordered solid or gradient fill. Gradient
// coordinates map the normalized layer rectangle to shader space, as in FIG.
type Paint struct {
	Kind     string         `json:"kind"`
	Opacity  *float32       `json:"opacity,omitempty"`
	Hidden   bool           `json:"hidden,omitempty"`
	Color    *Color         `json:"color,omitempty"`
	Gradient *PaintGradient `json:"gradient,omitempty"`
}
type PaintGradient struct {
	Transform [6]float32  `json:"transform"`
	Stops     []PaintStop `json:"stops"`
}
type PaintStop struct {
	Position float32 `json:"position"`
	Color    Color   `json:"color"`
}

// PaintStroke is a uniform solid rectangular border with miter joins.
// Alignment is INSIDE, CENTER or OUTSIDE. Text and vector strokes require
// additional outline authoring and are not admitted by this declaration.
type PaintStroke struct {
	Color Color   `json:"color"`
	Width float32 `json:"width"`
	Align string  `json:"align"`
}
type PaintStyle struct {
	Fills  []Paint      `json:"fills,omitempty"`
	Stroke *PaintStroke `json:"stroke,omitempty"`
}

func emptyPaintStyle(p PaintStyle) bool { return len(p.Fills) == 0 && p.Stroke == nil }
func checkPaintStyle(n Node, p PaintStyle) error {
	if emptyPaintStyle(p) {
		return nil
	}
	switch n.Type {
	case "FRAME", "RECTANGLE", "ELLIPSE", "VECTOR":
	default:
		return errors.New("native paints require a shape")
	}
	if n.Image != "" || len(p.Fills) > 0 && n.Fill != nil || len(p.Fills) > 16 {
		return errors.New("conflicting or excessive native fills")
	}
	for _, fill := range p.Fills {
		if fill.Opacity != nil && !unit(*fill.Opacity) {
			return errors.New("invalid paint opacity")
		}
		switch fill.Kind {
		case "SOLID":
			if !goodColor(fill.Color) || fill.Gradient != nil {
				return errors.New("invalid solid paint")
			}
		case "LINEAR", "RADIAL":
			g := fill.Gradient
			if fill.Color != nil || g == nil || len(g.Stops) < 2 || len(g.Stops) > 128 {
				return errors.New("invalid gradient paint")
			}
			for _, v := range g.Transform {
				if !finite(v) || math.Abs(float64(v)) > 1e6 {
					return errors.New("invalid gradient transform")
				}
			}
			m := g.Transform
			det := float64(m[0])*float64(m[4]) - float64(m[1])*float64(m[3])
			if math.Abs(det) < 1e-9 {
				return errors.New("singular gradient transform")
			}
			for i, s := range g.Stops {
				if !unit(s.Position) || !goodColor(&s.Color) || i > 0 && s.Position <= g.Stops[i-1].Position {
					return errors.New("gradient stops must be strictly increasing")
				}
			}
		default:
			return errors.New("unsupported native paint kind")
		}
	}
	if s := p.Stroke; s != nil {
		if n.Type != "FRAME" && n.Type != "RECTANGLE" || !goodColor(&s.Color) || !layoutLength(s.Width) || s.Width == 0 {
			return errors.New("invalid rectangular stroke")
		}
		switch s.Align {
		case "INSIDE", "CENTER", "OUTSIDE":
		default:
			return errors.New("invalid stroke alignment")
		}
	}
	return nil
}
func (n Node) PaintStyle() (PaintStyle, error) {
	p, e := decodeResource[PaintStyle](n, PaintExtension, 256<<10)
	if e == nil {
		e = checkPaintStyle(n, p)
	}
	return p, e
}

// SetPaintStyle replaces the advanced paint declaration. Supplying fills
// explicitly replaces a legacy solid fill. Images are not implicitly removed.
// Empty fills leave the existing legacy solid fill intact.
func (n *Node) SetPaintStyle(p PaintStyle) error {
	if n == nil {
		return errors.New("node required")
	}
	draft := *n
	if len(p.Fills) > 0 {
		draft.Fill = nil
	}
	if e := checkPaintStyle(draft, p); e != nil {
		return e
	}
	if e := setResource(&draft, PaintExtension, p, emptyPaintStyle(p), 256<<10); e != nil {
		return e
	}
	*n = draft
	return nil
}
func (d *Document) SetPaintStyle(ctx context.Context, id string, p PaintStyle) error {
	return d.editResource(ctx, id, func(n *Node) error { return n.SetPaintStyle(p) })
}

func (c Color) codecColor() codec.Color { return codec.Color{R: c.R, G: c.G, B: c.B, A: c.A} }
func (p Paint) opacity() float32 {
	if p.Opacity != nil {
		return *p.Opacity
	}
	return 1
}
func (p Paint) CodecPaint() codec.LayerPaint {
	result := codec.LayerPaint{Paint: codec.Paint{Visible: !p.Hidden, Opacity: p.opacity()}}
	if p.Kind == "SOLID" {
		result.Kind = "SOLID"
		result.Color = p.Color.codecColor()
		return result
	}
	result.Kind = "GRADIENT_" + p.Kind
	g := &codec.Gradient{Transform: p.Gradient.Transform}
	for _, s := range p.Gradient.Stops {
		g.Stops = append(g.Stops, codec.ColorStop{Position: s.Position, Color: s.Color.codecColor()})
	}
	result.Gradient = g
	return result
}

// DrawPaint maps a validated literal paint to the shared render format.
func (p Paint) DrawPaint(d render.Draw) render.Draw {
	if p.Kind == "SOLID" {
		c := *p.Color
		c.A *= p.opacity()
		d.ARGB = argb(c)
		return d
	}
	g := &render.Gradient{Kind: render.GradientLinear, Transform: p.Gradient.Transform}
	if p.Kind == "RADIAL" {
		g.Kind = render.GradientRadial
	}
	for _, s := range p.Gradient.Stops {
		c := s.Color
		c.A *= p.opacity()
		g.Stops = append(g.Stops, render.GradientStop{Position: s.Position, ARGB: argb(c)})
	}
	d.Gradient = g
	d.ARGB = 0xff000000
	return d
}
