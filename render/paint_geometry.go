package render

import (
	"encoding/binary"
	"errors"
	"math"
)

// GradientToWorld maps unit shader coordinates to output coordinates.
// It uses the same inverse normalized FIG transform as the Skia backend.
func GradientToWorld(d Draw) ([6]float64, error) {
	if d.Gradient == nil || d.Width <= 0 || d.Height <= 0 {
		return [6]float64{}, errors.New("gradient requires positive layer geometry")
	}
	m := d.Gradient.Transform
	a, b, c, e, f, g := float64(m[0]), float64(m[1]), float64(m[2]), float64(m[3]), float64(m[4]), float64(m[5])
	det := a*f - b*e
	if det == 0 || math.IsNaN(det) || math.IsInf(det, 0) {
		return [6]float64{}, errors.New("invalid gradient matrix")
	}
	w, h := float64(d.Width), float64(d.Height)
	local := [6]float64{w * f / det, -w * b / det, w * (b*g - f*c) / det, -h * e / det, h * a / det, h * (e*c - a*g) / det}
	t := d.Transform
	out := [6]float64{
		float64(t[0])*local[0] + float64(t[1])*local[3],
		float64(t[0])*local[1] + float64(t[1])*local[4],
		float64(t[0])*local[2] + float64(t[1])*local[5] + float64(t[2]),
		float64(t[3])*local[0] + float64(t[4])*local[3],
		float64(t[3])*local[1] + float64(t[4])*local[4],
		float64(t[3])*local[2] + float64(t[4])*local[5] + float64(t[5]),
	}
	for _, v := range out {
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > 1e12 {
			return [6]float64{}, errors.New("gradient matrix exceeds bounds")
		}
	}
	return out, nil
}

// RectStrokeOutline builds a local nonzero-winding filled border for the
// portable uniform miter-join rectangular stroke subset. Rounded corners
// use the same cubic approximation as the portable rounded shape path.
// The inner contour is reversed so partial-alpha borders composite once.
func RectStrokeOutline(d Draw) ([]byte, error) {
	if d.Op != Rectangle || d.Width <= 0 || d.Height <= 0 || d.StrokeWidth <= 0 ||
		d.StrokeJoin != "" && d.StrokeJoin != "MITER" || d.StrokeCap != "" && d.StrokeCap != "NONE" ||
		len(d.StrokeDashes) != 0 || d.StrokeSides != nil || d.StrokeMiterLimit != nil || d.IndependentCorners || d.CornerSmoothing != 0 || d.StrokeRadii != ([4]float32{}) && d.StrokeRadii != ([4]float32{d.Radius, d.Radius, d.Radius, d.Radius}) {
		return nil, errors.New("unsupported portable rectangle stroke")
	}
	var inner, outer float32
	switch d.StrokeAlign {
	case "CENTER", "":
		inner, outer = d.StrokeWidth/2, d.StrokeWidth/2
	case "INSIDE":
		inner = d.StrokeWidth
	case "OUTSIDE":
		outer = d.StrokeWidth
	default:
		return nil, errors.New("unsupported stroke alignment")
	}
	radius := min(d.Radius, d.Width/2, d.Height/2)
	outerRadius := radius
	if radius > 0 {
		outerRadius += outer
	}
	var path []byte
	emit := func(op byte, points ...float32) {
		path = append(path, op)
		for _, p := range points {
			path = binary.LittleEndian.AppendUint32(path, math.Float32bits(p))
		}
	}
	contour := func(x, y, w, h, r float32, reverse bool) {
		r = min(max(0, r), w/2, h/2)
		l, t, right, bottom := x, y, x+w, y+h
		if r == 0 {
			emit(1, l, t)
			if reverse {
				emit(2, l, bottom)
				emit(2, right, bottom)
				emit(2, right, t)
			} else {
				emit(2, right, t)
				emit(2, right, bottom)
				emit(2, l, bottom)
			}
			emit(0)
			return
		}
		const k float32 = .55228475
		emit(1, l+r, t)
		if !reverse {
			emit(2, right-r, t)
			emit(4, right-r+k*r, t, right, t+r-k*r, right, t+r)
			emit(2, right, bottom-r)
			emit(4, right, bottom-r+k*r, right-r+k*r, bottom, right-r, bottom)
			emit(2, l+r, bottom)
			emit(4, l+r-k*r, bottom, l, bottom-r+k*r, l, bottom-r)
			emit(2, l, t+r)
			emit(4, l, t+r-k*r, l+r-k*r, t, l+r, t)
		} else {
			emit(4, l+r-k*r, t, l, t+r-k*r, l, t+r)
			emit(2, l, bottom-r)
			emit(4, l, bottom-r+k*r, l+r-k*r, bottom, l+r, bottom)
			emit(2, right-r, bottom)
			emit(4, right-r+k*r, bottom, right, bottom-r+k*r, right, bottom-r)
			emit(2, right, t+r)
			emit(4, right, t+r-k*r, right-r+k*r, t, right-r, t)
			emit(2, l+r, t)
		}
		emit(0)
	}
	contour(-outer, -outer, d.Width+2*outer, d.Height+2*outer, outerRadius, false)
	if d.Width > 2*inner && d.Height > 2*inner {
		contour(inner, inner, d.Width-2*inner, d.Height-2*inner, max(0, radius-inner), true)
	}
	return path, nil
}
