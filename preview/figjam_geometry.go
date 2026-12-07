// The outlines and corner treatment follow design/packages/scene-graph/src/shape-with-text/geometry.ts.
// Copyright (c) 2026 Danila Poyarkov and OpenPencil contributors, MIT (design/LICENSE).
package preview

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/godeps/gofig/codec"
)

type jamPoint struct{ x, y float32 }
type jamPath []byte

func (p *jamPath) command(op byte, coords ...float32) {
	*p = append(*p, op)
	for _, v := range coords {
		*p = binary.LittleEndian.AppendUint32(*p, math.Float32bits(v))
	}
}
func (p *jamPath) move(x, y float32)              { p.command(1, x, y) }
func (p *jamPath) line(x, y float32)              { p.command(2, x, y) }
func (p *jamPath) cubic(a, b, c, d, e, f float32) { p.command(4, a, b, c, d, e, f) }
func (p *jamPath) close()                         { p.command(0) }

const jamKappa = 0.55228475

func jamPolygon(radius float32, xy ...float32) jamPath {
	count := len(xy) / 2
	at := func(i int) jamPoint { j := (i + count) % count * 2; return jamPoint{xy[j], xy[j+1]} }
	var path jamPath
	for i := range count {
		point := at(i)
		toward := func(other jamPoint) jamPoint {
			dx, dy := other.x-point.x, other.y-point.y
			length := float32(math.Hypot(float64(dx), float64(dy)))
			if length <= 0 {
				return point
			}
			t := min(radius, length/2) / length
			return jamPoint{point.x + dx*t, point.y + dy*t}
		}
		before, after := toward(at(i-1)), toward(at(i+1))
		if i == 0 {
			path.move(before.x, before.y)
		} else {
			path.line(before.x, before.y)
		}
		if radius > 0 {
			path.cubic(before.x+(point.x-before.x)*jamKappa, before.y+(point.y-before.y)*jamKappa, after.x+(point.x-after.x)*jamKappa, after.y+(point.y-after.y)*jamKappa, after.x, after.y)
		}
	}
	path.close()
	return path
}

func jamRoundedRect(w, h, r float32, tail bool) jamPath {
	r = min(r, w/2, h/2)
	k := r * (1 - jamKappa)
	var p jamPath
	p.move(r, 0)
	p.line(w-r, 0)
	p.cubic(w-k, 0, w, k, w, r)
	p.line(w, h-r)
	p.cubic(w, h-k, w-k, h, w-r, h)
	if tail {
		p.line(w*.38, h)
		p.line(w*.18, h/0.8)
		p.line(w*.22, h)
	}
	p.line(r, h)
	p.cubic(k, h, 0, h-k, 0, h-r)
	p.line(0, r)
	p.cubic(0, k, k, 0, r, 0)
	p.close()
	return p
}

func jamEllipse(w, h float32) jamPath {
	x, y := w/2, h/2
	kx, ky := x*jamKappa, y*jamKappa
	var p jamPath
	p.move(x, 0)
	p.cubic(x+kx, 0, w, y-ky, w, y)
	p.cubic(w, y+ky, x+kx, h, x, h)
	p.cubic(x-kx, h, 0, y+ky, 0, y)
	p.cubic(0, y-ky, x-kx, 0, x, 0)
	p.close()
	return p
}

func jamShape(kind string, w, h, r float32) (outline, details jamPath, err error) {
	sx, sy, m := w/2, h/2, min(w, h)
	poly := func(xy ...float32) jamPath { return jamPolygon(r, xy...) }
	box := func() jamPath { return poly(0, 0, w, 0, w, h, 0, h) }
	line := func(x, y, x1, y1 float32) { details.move(x, y); details.line(x1, y1) }
	switch kind {
	case "", "SQUARE":
		outline = box()
	case "ELLIPSE", "OR", "SUMMING_JUNCTION":
		outline = jamEllipse(w, h)
		if kind == "OR" {
			line(sx, 0, sx, h)
			line(0, sy, w, sy)
		}
		if kind == "SUMMING_JUNCTION" {
			dx, dy := sx/float32(math.Sqrt2), sy/float32(math.Sqrt2)
			line(sx+dx, sy-dy, sx-dx, sy+dy)
			line(sx+dx, sy+dy, sx-dx, sy-dy)
		}
	case "DIAMOND":
		outline = poly(sx, 0, w, sy, sx, h, 0, sy)
	case "TRIANGLE_UP":
		outline = poly(sx, 0, w, h, 0, h)
	case "TRIANGLE_DOWN":
		outline = poly(0, 0, w, 0, sx, h)
	case "ROUNDED_RECTANGLE":
		outline = jamRoundedRect(w, h, m*.4, false)
	case "PARALLELOGRAM_RIGHT", "PARALLELOGRAM_LEFT":
		s := min(h*.43, w*.45)
		if kind == "PARALLELOGRAM_RIGHT" {
			outline = poly(s, 0, w, 0, w-s, h, 0, h)
		} else {
			outline = poly(0, 0, w-s, 0, w, h, s, h)
		}
	case "TRAPEZOID":
		s := min(w*.2, h)
		outline = poly(s, 0, w-s, 0, w, h, 0, h)
	case "HEXAGON":
		s := min(w*.25, h*.5)
		outline = poly(s, 0, w-s, 0, w, sy, w-s, h, s, h, 0, sy)
	case "CHEVRON":
		s := min(w*.25, h*.5)
		outline = poly(0, 0, w-s, 0, w, sy, w-s, h, 0, h, s, sy)
	case "PENTAGON":
		outline = poly(sx, 0, w, h*.38, w*.81, h, w*.19, h, 0, h*.38)
	case "OCTAGON":
		c := m * .29
		outline = poly(c, 0, w-c, 0, w, c, w, h-c, w-c, h, c, h, 0, h-c, 0, c)
	case "PLUS":
		a, b := w/3, h/3
		outline = poly(a, 0, 2*a, 0, 2*a, b, w, b, w, 2*b, 2*a, 2*b, 2*a, h, a, h, a, 2*b, 0, 2*b, 0, b, a, b)
	case "ARROW_LEFT", "ARROW_RIGHT":
		s := min(w*.4, h*.5)
		if kind == "ARROW_LEFT" {
			outline = poly(w, h*.25, s, h*.25, s, 0, 0, sy, s, h, s, h*.75, w, h*.75)
		} else {
			outline = poly(0, h*.25, w-s, h*.25, w-s, 0, w, sy, w-s, h, w-s, h*.75, 0, h*.75)
		}
	case "STAR":
		var xy []float32
		for i := range 10 {
			sin, cos := math.Sincos(-math.Pi/2 + float64(i)*math.Pi/5)
			rad := float32(1)
			if i%2 == 1 {
				rad = .382
			}
			xy = append(xy, sx+float32(cos)*rad*sx, sy+float32(sin)*rad*sy+h*.05)
		}
		outline = poly(xy...)
	case "MANUAL_INPUT":
		outline = poly(0, h*.25, w, 0, w, h, 0, h)
	case "PREDEFINED_PROCESS", "INTERNAL_STORAGE":
		outline = box()
		e := m * .15
		if kind == "PREDEFINED_PROCESS" {
			e = min(w*.1, sy)
			line(w-e, 0, w-e, h)
		} else {
			line(0, e, w, e)
		}
		line(e, 0, e, h)
	case "ENG_FILE":
		f := m * .25
		outline = poly(0, 0, w-f, 0, w, f, w, h, 0, h)
		line(w-f, 0, w-f, f)
		details.line(w, f)
	case "ENG_FOLDER":
		tab := min(h*.18, w*.2)
		outline = poly(0, 0, w*.4, 0, w*.4+tab, tab, w, tab, w, h, 0, h)
	case "SHIELD":
		outline.move(0, 0)
		outline.line(w, 0)
		outline.line(w, h*.45)
		outline.cubic(w, h*.75, w*.75, h*.9, sx, h)
		outline.cubic(w*.25, h*.9, 0, h*.75, 0, h*.45)
		outline.close()
	case "ENG_DATABASE":
		ry := min(float32(24), h*.25, w*.25)
		kx, ky := sx*jamKappa, ry*jamKappa
		outline.move(0, ry)
		outline.cubic(0, ry-ky, sx-kx, 0, sx, 0)
		outline.cubic(sx+kx, 0, w, ry-ky, w, ry)
		outline.line(w, h-ry)
		outline.cubic(w, h-ry+ky, sx+kx, h, sx, h)
		outline.cubic(sx-kx, h, 0, h-ry+ky, 0, h-ry)
		outline.close()
		details.move(0, ry)
		details.cubic(0, ry+ky, sx-kx, ry*2, sx, ry*2)
		details.cubic(sx+kx, ry*2, w, ry+ky, w, ry)
	case "ENG_QUEUE":
		rx := min(w*.15, h*.25)
		kx, ky := rx*jamKappa, sy*jamKappa
		outline.move(rx, 0)
		outline.line(w-rx, 0)
		outline.cubic(w-rx+kx, 0, w, sy-ky, w, sy)
		outline.cubic(w, sy+ky, w-rx+kx, h, w-rx, h)
		outline.line(rx, h)
		outline.cubic(rx-kx, h, 0, sy+ky, 0, sy)
		outline.cubic(0, sy-ky, rx-kx, 0, rx, 0)
		outline.close()
		details.move(w-rx, 0)
		details.cubic(w-rx-kx, 0, w-rx*2, sy-ky, w-rx*2, sy)
		details.cubic(w-rx*2, sy+ky, w-rx-kx, h, w-rx, h)
	case "DOCUMENT_SINGLE", "DOCUMENT_MULTIPLE":
		o := float32(0)
		if kind == "DOCUMENT_MULTIPLE" {
			o = m * .06
			line(o, 2*o, o, o)
			details.line(w-o, o)
			details.line(w-o, h-2*o)
			line(2*o, o, 2*o, 0)
			details.line(w, 0)
			details.line(w, h-3*o)
		}
		y := 2 * o
		pw, ph := w-2*o, h-2*o
		wave := ph * .1
		base := y + ph - wave
		outline.move(0, y)
		outline.line(pw, y)
		outline.line(pw, base)
		outline.cubic(pw*.8, base-wave*1.2, pw*.7, base-wave*1.2, pw*.5, base)
		outline.cubic(pw*.3, base+wave, pw*.2, base+wave, 0, base)
		outline.close()
	case "SPEECH_BUBBLE":
		outline = jamRoundedRect(w, h*.8, min(w, h*.8)*.2, true)
	default:
		return nil, nil, fmt.Errorf("unknown FigJam shape %q", kind)
	}
	return outline, details, nil
}

func jamLabelBox(kind string, w, h float32) codec.Bounds {
	p := float32(16)
	if min(w, h) < 100 {
		p = 8
	}
	l, t, r, b := p, p, p, p
	switch kind {
	case "ROUNDED_RECTANGLE":
		if w >= 300 {
			l, t, r, b = 2*p, 2*p, 2*p, 2*p
		}
	case "ELLIPSE", "SUMMING_JUNCTION", "OR":
		if w > 0 {
			label := float32(math.Round(float64(w) / math.Sqrt2))
			l = (w - label) / 2
			t = (h - h*float32(math.Sqrt(max(0, 1-float64(label/w)*float64(label/w))))) / 2
			r, b = l, t
		}
	case "DIAMOND":
		l, r, t, b = w/4+4, w/4+4, h/4+4, h/4+4
	case "TRIANGLE_UP", "TRIANGLE_DOWN":
		if w > 0 {
			d := 4 * h / w
			l, r, t, b = w/4, w/4, h/2+d, 8+d
			if kind == "TRIANGLE_DOWN" {
				t, b = b, t
			}
		}
	case "PARALLELOGRAM_RIGHT", "PARALLELOGRAM_LEFT":
		l, r = 13*w/62+6, 13*w/62+6
	case "ENG_DATABASE":
		cap := min(float32(24), w/4, h/4)
		t, b = 2*cap+p, cap
	case "ENG_QUEUE":
		l, r = 24, 64
	case "ENG_FILE":
		t, b = 64, 64
	case "ENG_FOLDER":
		t = 60
	case "TRAPEZOID":
		l, r = 16*w/121, 16*w/121
	case "HEXAGON":
		l, r = 8*w/121, 8*w/121
	case "PREDEFINED_PROCESS":
		l, r, t, b = 32, 32, 16, 16
		if w >= 300 {
			l, r, t, b = 48, 48, 24, 24
		}
	case "INTERNAL_STORAGE":
		l, t, r, b = 24, 24, 16, 16
		if w >= 300 {
			l, t, r, b = 40, 40, 24, 24
		}
	case "SHIELD":
		t, b = h*.075, h*.1977
	case "DOCUMENT_SINGLE":
		b = 28
	case "DOCUMENT_MULTIPLE":
		l, b = 32, 28
	case "MANUAL_INPUT":
		t = 24
	case "CHEVRON":
		l, r = 43, 43
	case "PENTAGON":
		l, r, t, b = w*.115, w*.115, h*.27403, h*.08454
	case "OCTAGON":
		l, r, t, b = w*.11466, w*.11466, h*.1193, h*.1193
	case "STAR":
		l, r, t, b = w*.19531, w*.19531, h*.3028, h*.109
	case "PLUS":
		t, b = h*5/18, h*5/18
	case "ARROW_LEFT":
		l, t, b = 54, h*.25465, h*.25465
	case "ARROW_RIGHT":
		r, t, b = 54, h*.25465, h*.25465
	case "SPEECH_BUBBLE":
		b = p + min(32, min(w, h)/8)
	}
	if l+r > w {
		l = w * l / (l + r)
	}
	if t+b > h {
		t = h * t / (t + b)
	}
	return codec.Bounds{X: l, Y: t, Width: max(0, w-l-r), Height: max(0, h-t-b)}
}
