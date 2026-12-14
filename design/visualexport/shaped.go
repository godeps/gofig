package visualexport

import (
	"context"
	"math"

	"github.com/godeps/gofig/render"
	"github.com/godeps/gofig/render/textshape"
)

func shapedText(ctx context.Context, d render.Draw, g geometry, c *textshape.Catalog) (textshape.Paragraph, error) {
	if c == nil || d.Transform[0] != d.Transform[4] || g.w != math.Trunc(g.w) || g.h != math.Trunc(g.h) || g.w > 8192 || g.h > 8192 || !validXML(d.Characters) {
		return textshape.Paragraph{}, ErrUnsupported
	}
	return c.Layout(ctx, d, int(g.w), int(g.h), d.Transform[0])
}

func svgShapedText(ctx context.Context, b *builder, p textshape.Paragraph) error {
	return p.WalkOutlines(ctx, func(argb uint32, commands []textshape.OutlineCommand) error {
		b.f("<path fill=\"%s\" fill-opacity=\"%s\" d=\"", color(argb), alpha(argb))
		for _, cmd := range commands {
			if err := ctx.Err(); err != nil {
				return err
			}
			point := func(i int) string { return pdfNum(float64(cmd.Points[i])) + " " + pdfNum(float64(cmd.Points[i+1])) }
			switch cmd.Op {
			case 1:
				b.add("M" + point(0))
			case 2:
				b.add("L" + point(0))
			case 3:
				b.add("Q" + point(0) + " " + point(2))
			case 4:
				b.add("C" + point(0) + " " + point(2) + " " + point(4))
			default:
				return ErrUnsupported
			}
			if b.err != nil {
				return b.err
			}
		}
		b.add("\"/>\n")
		return b.err
	})
}

func pdfShapedPath(b *builder, commands []textshape.OutlineCommand) error {
	var x, y float64
	for _, cmd := range commands {
		a, c := float64(cmd.Points[0]), float64(cmd.Points[1])
		switch cmd.Op {
		case 1:
			b.f("%s %s m\n", pdfNum(a), pdfNum(c))
			x, y = a, c
		case 2:
			b.f("%s %s l\n", pdfNum(a), pdfNum(c))
			x, y = a, c
		case 3:
			ex, ey := float64(cmd.Points[2]), float64(cmd.Points[3])
			b.f("%s %s %s %s %s %s c\n", pdfNum(x+2*(a-x)/3), pdfNum(y+2*(c-y)/3), pdfNum(ex+2*(a-ex)/3), pdfNum(ey+2*(c-ey)/3), pdfNum(ex), pdfNum(ey))
			x, y = ex, ey
		case 4:
			ex, ey := float64(cmd.Points[4]), float64(cmd.Points[5])
			b.f("%s %s %s %s %s %s c\n", pdfNum(a), pdfNum(c), pdfNum(float64(cmd.Points[2])), pdfNum(float64(cmd.Points[3])), pdfNum(ex), pdfNum(ey))
			x, y = ex, ey
		default:
			return ErrUnsupported
		}
		if b.err != nil {
			return b.err
		}
	}
	b.add("f\n")
	return b.err
}
