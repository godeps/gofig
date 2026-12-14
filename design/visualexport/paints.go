package visualexport

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"strings"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/render"
)

type pathCommand struct {
	op byte
	xy [6]float64
}

func readCommands(ctx context.Context, d render.Draw, visit func(pathCommand) error) error {
	raw, err := codec.TransformPath(ctx, d.Encoded, d.Transform)
	if err != nil {
		return err
	}
	for len(raw) > 0 {
		if err = ctx.Err(); err != nil {
			return err
		}
		op := raw[0]
		raw = raw[1:]
		if op > 4 {
			return ErrUnsupported
		}
		count := [5]int{0, 2, 2, 4, 6}[op]
		if len(raw) < 4*count {
			return ErrUnsupported
		}
		c := pathCommand{op: op}
		for i := range count {
			v := float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[4*i:])))
			if math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > 1<<24 {
				return ErrUnsupported
			}
			c.xy[i] = v
		}
		raw = raw[4*count:]
		if err = visit(c); err != nil {
			return err
		}
	}
	return nil
}
func outlinedStroke(d render.Draw) (render.Draw, error) {
	if d.StrokeWidth == 0 {
		return d, nil
	}
	commands, err := render.RectStrokeOutline(d)
	if err != nil {
		return d, ErrUnsupported
	}
	d.Op, d.Encoded = render.Path, commands
	d.StrokeWidth, d.Radius = 0, 0
	d.StrokeAlign, d.StrokeJoin, d.StrokeCap = "", "", ""
	return d, nil
}
func svgMatrix(m [6]float64) string {
	return fmt.Sprintf("matrix(%s %s %s %s %s %s)", number(m[0]), number(m[3]), number(m[1]), number(m[4]), number(m[2]), number(m[5]))
}
func pdfMatrix(m [6]float64) string {
	return fmt.Sprintf("%s %s %s %s %s %s", pdfNum(m[0]), pdfNum(m[3]), pdfNum(m[1]), pdfNum(m[4]), pdfNum(m[2]), pdfNum(m[5]))
}
func writeSVGPaint(ctx context.Context, b *builder, d render.Draw, g geometry, index int) error {
	var err error
	d, err = outlinedStroke(d)
	if err != nil {
		return err
	}
	fill := fmt.Sprintf("fill=\"%s\" fill-opacity=\"%s\"", color(d.ARGB), alpha(d.ARGB))
	if grad := d.Gradient; grad != nil {
		m, e := render.GradientToWorld(d)
		if e != nil {
			return e
		}
		tag, params := "linearGradient", "x1=\"0\" y1=\"0.5\" x2=\"1\" y2=\"0.5\""
		if grad.Kind == render.GradientRadial {
			tag, params = "radialGradient", "cx=\"0.5\" cy=\"0.5\" r=\"0.5\""
		}
		if grad.Kind != render.GradientLinear && grad.Kind != render.GradientRadial {
			return ErrUnsupported
		}
		b.f("<defs><%s id=\"paint-%d\" gradientUnits=\"userSpaceOnUse\" gradientTransform=\"%s\" spreadMethod=\"pad\" %s>", tag, index, svgMatrix(m), params)
		for _, s := range grad.Stops {
			b.f("<stop offset=\"%s\" stop-color=\"%s\" stop-opacity=\"%s\"/>", number(float64(s.Position)), color(s.ARGB), alpha(s.ARGB))
		}
		b.f("</%s></defs>\n", tag)
		fill = fmt.Sprintf("fill=\"url(#paint-%d)\"", index)
	}
	switch d.Op {
	case render.Rectangle:
		rx, ry := cornerRadii(g, d)
		b.f("<rect x=\"%s\" y=\"%s\" width=\"%s\" height=\"%s\" rx=\"%s\" ry=\"%s\" %s/>\n", number(g.x), number(g.y), number(g.w), number(g.h), number(rx), number(ry), fill)
	case render.Ellipse:
		b.f("<ellipse cx=\"%s\" cy=\"%s\" rx=\"%s\" ry=\"%s\" %s/>\n", number(g.x+g.w/2), number(g.y+g.h/2), number(g.w/2), number(g.h/2), fill)
	case render.Path:
		rule := "nonzero"
		if d.EvenOdd {
			rule = "evenodd"
		}
		b.f("<path %s fill-rule=\"%s\" d=\"", fill, rule)
		err = readCommands(ctx, d, func(c pathCommand) error {
			point := func(i int) string { return number(c.xy[i]) + " " + number(c.xy[i+1]) }
			switch c.op {
			case 0:
				b.add("Z")
			case 1:
				b.add("M" + point(0))
			case 2:
				b.add("L" + point(0))
			case 3:
				b.add("Q" + point(0) + " " + point(2))
			case 4:
				b.add("C" + point(0) + " " + point(2) + " " + point(4))
			}
			return b.err
		})
		if err != nil {
			return err
		}
		b.add("\"/>\n")
	default:
		return ErrUnsupported
	}
	return b.err
}

func pdfPaintGeometry(ctx context.Context, b *builder, d render.Draw, g geometry) error {
	switch d.Op {
	case render.Rectangle:
		rx, ry := cornerRadii(g, d)
		pdfRounded(b, g, rx, ry)
	case render.Ellipse:
		pdfEllipse(b, g)
	case render.Path:
		var x, y, startX, startY float64
		return readCommands(ctx, d, func(c pathCommand) error {
			a, z := c.xy[0], c.xy[1]
			switch c.op {
			case 0:
				b.add("h\n")
				x, y = startX, startY
			case 1:
				b.f("%s %s m\n", pdfNum(a), pdfNum(z))
				x, y = a, z
				startX, startY = x, y
			case 2:
				b.f("%s %s l\n", pdfNum(a), pdfNum(z))
				x, y = a, z
			case 3:
				ex, ey := c.xy[2], c.xy[3]
				b.f("%s %s %s %s %s %s c\n", pdfNum(x+2*(a-x)/3), pdfNum(y+2*(z-y)/3), pdfNum(ex+2*(a-ex)/3), pdfNum(ey+2*(z-ey)/3), pdfNum(ex), pdfNum(ey))
				x, y = ex, ey
			case 4:
				ex, ey := c.xy[4], c.xy[5]
				b.f("%s %s %s %s %s %s c\n", pdfNum(a), pdfNum(z), pdfNum(c.xy[2]), pdfNum(c.xy[3]), pdfNum(ex), pdfNum(ey))
				x, y = ex, ey
			}
			return b.err
		})
	default:
		return ErrUnsupported
	}
	return b.err
}

// pdfShading emits a standard stitched linear/radial shading in unit
// gradient coordinates. Pad endpoint stops before constructing the
// piecewise function. Alpha uses a separate grayscale shading when needed.
func pdfShading(p *pdfFile, g *render.Gradient, gray bool) (int, error) {
	if len(g.Stops) < 2 || len(g.Stops) > 512 {
		return 0, ErrUnsupported
	}
	stops := append([]render.GradientStop(nil), g.Stops...)
	if stops[0].Position > 0 {
		v := stops[0]
		v.Position = 0
		stops = append([]render.GradientStop{v}, stops...)
	}
	if stops[len(stops)-1].Position < 1 {
		v := stops[len(stops)-1]
		v.Position = 1
		stops = append(stops, v)
	}
	var functions, bounds, enc strings.Builder
	channels := func(argb uint32) string {
		if gray {
			return pdfNum(float64(argb>>24) / 255)
		}
		return pdfNum(float64(uint8(argb>>16))/255) + " " + pdfNum(float64(uint8(argb>>8))/255) + " " + pdfNum(float64(uint8(argb))/255)
	}
	for i := 1; i < len(stops); i++ {
		a, b := stops[i-1], stops[i]
		// PDF stitching bounds must be strictly increasing even after
		// decimal serialization.
		if b.Position <= a.Position || pdfNum(float64(a.Position)) == pdfNum(float64(b.Position)) {
			return 0, ErrUnsupported
		}
		fmt.Fprintf(&functions, " << /FunctionType 2 /Domain [0 1] /C0 [%s] /C1 [%s] /N 1 >>", channels(a.ARGB), channels(b.ARGB))
		if i < len(stops)-1 {
			fmt.Fprintf(&bounds, " %s", pdfNum(float64(b.Position)))
		}
		enc.WriteString(" 0 1")
	}
	function := fmt.Sprintf("<< /FunctionType 3 /Domain [0 1] /Functions [%s] /Bounds [%s] /Encode [%s] >>", functions.String(), bounds.String(), enc.String())
	kind, coords := 2, "0 0.5 1 0.5"
	if g.Kind == render.GradientRadial {
		kind, coords = 3, "0.5 0.5 0 0.5 0.5 0.5"
	} else if g.Kind != render.GradientLinear {
		return 0, ErrUnsupported
	}
	colorSpace := "/DeviceRGB"
	if gray {
		colorSpace = "/DeviceGray"
	}
	return p.add([]byte(fmt.Sprintf("<< /ShadingType %d /ColorSpace %s /Coords [%s] /Function %s /Extend [true true] >>", kind, colorSpace, coords, function)))
}
func pdfGradientMask(p *pdfFile, g *render.Gradient, m [6]float64, width, height int) (int, error) {
	id, err := pdfShading(p, g, true)
	if err != nil {
		return 0, err
	}
	var content builder
	content.f("q\n%s cm\n/Sh%d sh\nQ\n", pdfMatrix(m), id)
	dict := fmt.Sprintf("/Type /XObject /Subtype /Form /FormType 1 /BBox [0 0 %d %d] /Group << /S /Transparency /CS /DeviceGray /I true /K false >> /Resources << /Shading << /Sh%d %d 0 R >> >>", width, height, id, id)
	form, err := p.add(stream(dict, content.b.Bytes()))
	if err != nil {
		return 0, err
	}
	return p.add([]byte(fmt.Sprintf("<< /Type /ExtGState /ca 1 /CA 1 /SMask << /S /Luminosity /G %d 0 R >> >>", form)))
}
