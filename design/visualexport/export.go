// Package visualexport writes self-contained SVG and static HTML/CSS from
// the independently editable GoFig subset. It does not promise browser
// pixel parity or arbitrary HTML/CSS round trips.
package visualexport

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"golang.org/x/text/unicode/bidi"
	"html"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/godeps/gofig/design"
	"github.com/godeps/gofig/design/scene"
	"github.com/godeps/gofig/preview"
	"github.com/godeps/gofig/render"
	"github.com/godeps/gofig/render/fontfallback"
	"github.com/godeps/gofig/render/textlayout"
	"github.com/godeps/gofig/render/textshape"
	_ "golang.org/x/image/webp"
)

const maxOutput = 96 << 20

var ErrUnsupported = errors.New("gofig visual export: unsupported semantics")

type Format string

const (
	SVG  Format = "svg"
	HTML Format = "html"
	PDF  Format = "pdf"
)

// Options specifies a selected node and explicit page-coordinate viewport.
// Fonts are used to calculate line breaks; font files are not embedded.
type Options struct {
	Selection string
	Viewport  preview.Viewport
	Fonts     *fontfallback.Catalog
	// Shaping emits positioned vector glyph outlines, with accessible source text in SVG/HTML.
	Shaping *textshape.Catalog
}

type builder struct {
	b   bytes.Buffer
	err error
}

func (b *builder) add(s string) {
	if b.err != nil {
		return
	}
	if len(s) > maxOutput-b.b.Len() {
		b.err = errors.New("visual export byte budget exceeded")
		return
	}
	b.b.WriteString(s)
}
func (b *builder) f(format string, args ...any) { b.add(fmt.Sprintf(format, args...)) }
func (b *builder) imageURL(data []byte) string {
	if b.err != nil {
		return ""
	}
	if base64.StdEncoding.EncodedLen(len(data)) > maxOutput-b.b.Len() {
		b.err = errors.New("visual export image budget exceeded")
		return ""
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 16384 || cfg.Height > 16384 || int64(cfg.Width)*int64(cfg.Height) > 64<<20 {
		b.err = errors.New("invalid image in visual export")
		return ""
	}
	switch kind {
	case "png", "jpeg", "webp":
	default:
		b.err = ErrUnsupported
		return ""
	}
	return "data:image/" + kind + ";base64," + base64.StdEncoding.EncodeToString(data)
}

func number(v float64) string  { return strconv.FormatFloat(v, 'f', -1, 64) }
func color(argb uint32) string { return fmt.Sprintf("#%06x", argb&0xffffff) }
func alpha(argb uint32) string { return number(float64(argb>>24) / 255) }
func cssColor(argb uint32) string {
	return fmt.Sprintf("rgba(%d,%d,%d,%s)", uint8(argb>>16), uint8(argb>>8), uint8(argb), alpha(argb))
}
func escape(s string) string { return html.EscapeString(s) }
func cssFamily(s string) string {
	// Encode every code point as a terminated CSS hex escape inside a
	// quoted family. No input can inject a new declaration or URL.
	var b strings.Builder
	b.WriteByte('\'')
	for _, r := range s {
		fmt.Fprintf(&b, "\\%x ", r)
	}
	b.WriteByte('\'')
	return b.String()
}
func validXML(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r != 9 && r != 10 && r != 13 && (r < 0x20 || r == 0xfffe || r == 0xffff) {
			return false
		}
	}
	return true
}

type geometry struct{ x, y, w, h float64 }

func box(d render.Draw) (geometry, error) {
	a := d.Transform
	g := geometry{x: float64(a[2]), y: float64(a[5]), w: float64(d.Width) * float64(a[0]), h: float64(d.Height) * float64(a[4])}
	if a[1] != 0 || a[3] != 0 || a[0] <= 0 || a[4] <= 0 {
		return g, ErrUnsupported
	}
	for _, v := range []float64{g.x, g.y, g.w, g.h} {
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > 1<<24 {
			return g, ErrUnsupported
		}
	}
	return g, nil
}
func simpleText(s string) bool {
	for _, r := range s {
		prop, _ := bidi.LookupRune(r)
		switch prop.Class() {
		case bidi.R, bidi.AL, bidi.AN:
			return false
		}
		if unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	return true
}
func textFit(d render.Draw, g geometry, c *fontfallback.Catalog) (textlayout.Result, error) {
	if d.Characters == "" {
		return textlayout.Result{}, nil
	}
	if c == nil || d.FontItalic || d.FontWeight != 400 || d.TextRTL || !simpleText(d.Characters) || d.Transform[0] != d.Transform[4] ||
		g.w != math.Trunc(g.w) || g.h != math.Trunc(g.h) || !validXML(d.Characters) || !validXML(d.FontFamily) {
		return textlayout.Result{}, fmt.Errorf("%w: text requires an explicit font catalog and regular LTR integral frame", ErrUnsupported)
	}
	size := float64(d.FontSize) * float64(d.Transform[0])
	return textlayout.Layout(c, textlayout.Constraints{Text: d.Characters, FontFamily: d.FontFamily, FontSize: size, MinFontSize: size, Width: int(g.w), Height: int(g.h), Policy: textlayout.WrapOnly})
}

// cornerRadii clamps the uniform local radius after viewport scaling.
func cornerRadii(g geometry, d render.Draw) (float64, float64) {
	return min(g.w/2, float64(d.Radius)*float64(d.Transform[0])), min(g.h/2, float64(d.Radius)*float64(d.Transform[4]))
}

// bitmapCrop returns the destination geometry of the full source bitmap
// for a normalized crop. The caller clips it to the original layer.
func bitmapCrop(g geometry, c *[6]float32) (geometry, error) {
	if c == nil {
		return g, nil
	}
	if c[1] != 0 || c[3] != 0 || c[0] <= 0 || c[4] <= 0 || c[2] < 0 || c[5] < 0 || c[0]+c[2] > 1 || c[4]+c[5] > 1 {
		return geometry{}, ErrUnsupported
	}
	iw, ih := g.w/float64(c[0]), g.h/float64(c[4])
	if iw > 1e8 || ih > 1e8 {
		return geometry{}, ErrUnsupported
	}
	return geometry{x: g.x - iw*float64(c[2]), y: g.y - ih*float64(c[5]), w: iw, h: ih}, nil
}

func positioned(g geometry) string {
	return fmt.Sprintf("position:absolute;left:%spx;top:%spx;width:%spx;height:%spx;", number(g.x), number(g.y), number(g.w), number(g.h))
}

// Write builds a bounded result before writing. Source-backed documents,
// unsupported features and unmeasurable text fail without output. The caller
// remains responsible for atomic publication of the writer's destination.
func Write(ctx context.Context, w io.Writer, d *design.Document, f Format, o Options) error {
	if w == nil || f != SVG && f != HTML && f != PDF {
		return errors.New("invalid visual export format or writer")
	}
	s, err := scene.Project(ctx, d, o.Selection, o.Viewport)
	if err != nil {
		return err
	}
	for _, draw := range s.Frame.Draws {
		if o.Shaping == nil && draw.Op == render.Text && (len(draw.TextRuns) != 0 || len(draw.FontAxes) != 0 || len(draw.FontFeatures) != 0 || draw.LineHeight != 0 || draw.LetterSpacing != 0 || draw.ParagraphSpacing != 0 || draw.TextAlign != "" && draw.TextAlign != "LEFT" || draw.TextValign != "" && draw.TextValign != "TOP") {
			return fmt.Errorf("%w: advanced typography requires shaped PNG or editable FIG export", ErrUnsupported)
		}
		switch draw.Op {
		case render.Rectangle, render.Ellipse, render.Image, render.Text, render.Path, render.BeginOpacityGroup, render.BeginClip, render.EndGroup:
		default:
			return fmt.Errorf("%w: unsupported drawing operation", ErrUnsupported)
		}
		if draw.Gradient != nil {
			if draw.Op != render.Rectangle && draw.Op != render.Ellipse && draw.Op != render.Path || draw.StrokeWidth != 0 || draw.Gradient.Kind != render.GradientLinear && draw.Gradient.Kind != render.GradientRadial {
				return ErrUnsupported
			}
			if _, e := render.GradientToWorld(draw); e != nil {
				return e
			}
		}
		if draw.StrokeWidth != 0 {
			if _, e := render.RectStrokeOutline(draw); e != nil {
				return ErrUnsupported
			}
		}
		if draw.Op != render.Rectangle && draw.Radius != 0 || draw.ImageFit == render.ImageTile {
			return fmt.Errorf("%w: unsupported appearance export", ErrUnsupported)
		}
	}
	if f == PDF {
		return writePDF(ctx, w, s, o)
	}
	var b builder
	width, height := s.Frame.Width, s.Frame.Height
	if f == SVG {
		b.f("<svg xmlns=\"http://www.w3.org/2000/svg\" width=\"%d\" height=\"%d\" viewBox=\"0 0 %d %d\">\n", width, height, width, height)
		b.f("<rect width=\"%d\" height=\"%d\" fill=\"%s\" fill-opacity=\"%s\"/>\n", width, height, color(s.Frame.BackgroundARGB), alpha(s.Frame.BackgroundARGB))
	} else {
		b.add("<!doctype html>\n<html lang=\"en\"><head><meta charset=\"utf-8\"><meta http-equiv=\"Content-Security-Policy\" content=\"default-src 'none'; img-src data:; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'\"><meta name=\"viewport\" content=\"width=device-width, initial-scale=1\"><title>GoFig export</title></head>\n")
		b.f("<body style=\"margin:0\"><main style=\"position:relative;overflow:hidden;width:%dpx;height:%dpx;background:%s\">\n", width, height, cssColor(s.Frame.BackgroundARGB))
	}
	layerIDs := map[string]bool{}
	for i, op := range s.Frame.Draws {
		if err := ctx.Err(); err != nil {
			return err
		}
		layer := s.Layers[i]
		if !validXML(layer.Name) {
			return errors.New("layer name contains non-XML characters")
		}
		groupAttrs := fmt.Sprintf("data-node-id=\"%s\" data-name=\"%s\"", escape(layer.ID), escape(layer.Name))
		switch op.Op {
		case render.BeginOpacityGroup:
			if f == SVG {
				b.f("<g %s opacity=\"%s\">\n", groupAttrs, alpha(op.ARGB))
			} else {
				b.f("<div %s style=\"position:absolute;inset:0;isolation:isolate;opacity:%s;\">\n", groupAttrs, alpha(op.ARGB))
			}
			continue
		case render.BeginClip:
			g, e := box(op)
			if e != nil {
				return e
			}
			if f == SVG {
				b.f("<clipPath id=\"group-clip-%d\" clipPathUnits=\"userSpaceOnUse\"><rect x=\"%s\" y=\"%s\" width=\"%s\" height=\"%s\"/></clipPath>\n<g %s clip-path=\"url(#group-clip-%d)\">\n", i, number(g.x), number(g.y), number(g.w), number(g.h), groupAttrs, i)
			} else {
				x0, y0 := max(0.0, min(float64(width), g.x)), max(0.0, min(float64(height), g.y))
				x1, y1 := max(x0, min(float64(width), g.x+g.w)), max(y0, min(float64(height), g.y+g.h))
				b.f("<div %s style=\"position:absolute;inset:0;clip-path:inset(%spx %spx %spx %spx);\">\n", groupAttrs, number(y0), number(float64(width)-x1), number(float64(height)-y1), number(x0))
			}
			continue
		case render.EndGroup:
			if f == SVG {
				b.add("</g>\n")
			} else {
				b.add("</div>\n")
			}
			continue
		}
		g, err := box(op)
		if err != nil {
			return err
		}
		if !validXML(layer.Name) {
			return errors.New("layer name contains non-XML characters")
		}
		if g.w == 0 || g.h == 0 {
			continue
		}
		id := escape(layer.ID)
		name := escape(layer.Name)
		svgID := id
		if layerIDs[layer.ID] {
			svgID = fmt.Sprintf("%s-d%d", id, i)
		}
		layerIDs[layer.ID] = true
		tag := fmt.Sprintf("id=\"n-%s\" data-node-id=\"%s\" data-name=\"%s\"", svgID, id, name)
		if f == SVG {
			b.f("<g %s>\n<title>%s</title>\n", tag, name)
		}
		if op.Op == render.Path || op.Gradient != nil || op.StrokeWidth != 0 {
			if f == HTML {
				b.f("<svg %s xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 %d %d\" style=\"position:absolute;inset:0;width:100%%;height:100%%;overflow:visible;\">\n", tag, width, height)
			}
			if e := writeSVGPaint(ctx, &b, op, g, i); e != nil {
				return e
			}
			if f == SVG {
				b.add("</g>\n")
			} else {
				b.add("</svg>\n")
			}
			if b.err != nil {
				return b.err
			}
			continue
		}
		switch op.Op {
		case render.Rectangle, render.Ellipse:
			if f == SVG {
				if op.Op == render.Rectangle {
					rx, ry := cornerRadii(g, op)
					b.f("<rect x=\"%s\" y=\"%s\" width=\"%s\" height=\"%s\" rx=\"%s\" ry=\"%s\" fill=\"%s\" fill-opacity=\"%s\"/>\n", number(g.x), number(g.y), number(g.w), number(g.h), number(rx), number(ry), color(op.ARGB), alpha(op.ARGB))
				} else {
					b.f("<ellipse cx=\"%s\" cy=\"%s\" rx=\"%s\" ry=\"%s\" fill=\"%s\" fill-opacity=\"%s\"/>\n", number(g.x+g.w/2), number(g.y+g.h/2), number(g.w/2), number(g.h/2), color(op.ARGB), alpha(op.ARGB))
				}
			} else {
				style := positioned(g) + "background:" + cssColor(op.ARGB) + ";"
				if op.Op == render.Ellipse {
					style += "border-radius:50%;"
				} else if op.Radius != 0 {
					rx, ry := cornerRadii(g, op)
					style += "border-radius:" + number(rx) + "px / " + number(ry) + "px;"
				}
				b.f("<div %s style=\"%s\"></div>\n", tag, escape(style))
			}
		case render.Image:
			url := b.imageURL(op.Encoded)
			if b.err != nil {
				return b.err
			}
			bitmap, err := bitmapCrop(g, op.ImageCrop)
			if err != nil {
				return err
			}
			aspect, fit := "xMidYMid slice", "cover"
			if op.ImageFit == render.ImageContain {
				aspect, fit = "xMidYMid meet", "contain"
			}
			if op.ImageCrop != nil {
				aspect, fit = "none", "fill"
			}
			if f == SVG {
				b.f("<clipPath id=\"clip-%d\"><rect x=\"%s\" y=\"%s\" width=\"%s\" height=\"%s\"/></clipPath>\n", i, number(g.x), number(g.y), number(g.w), number(g.h))
				b.f("<image x=\"%s\" y=\"%s\" width=\"%s\" height=\"%s\" preserveAspectRatio=\"%s\" clip-path=\"url(#clip-%d)\" href=\"%s\"/>\n", number(bitmap.x), number(bitmap.y), number(bitmap.w), number(bitmap.h), aspect, i, url)
			} else if op.ImageCrop != nil {
				bitmap.x -= g.x
				bitmap.y -= g.y
				b.f("<div %s style=\"%s\"><img alt=\"%s\" style=\"%s\" src=\"%s\"></div>\n", tag, escape(positioned(g)+"overflow:hidden;"), name, escape(positioned(bitmap)+"object-fit:fill;"), url)
			} else {
				b.f("<img %s alt=\"%s\" style=\"%s\" src=\"%s\">\n", tag, name, escape(positioned(g)+"object-fit:"+fit+";object-position:center;"), url)
			}
		case render.Text:
			if o.Shaping != nil {
				if op.Characters == "" {
					break
				}
				paragraph, e := shapedText(ctx, op, g, o.Shaping)
				if e != nil {
					return fmt.Errorf("text node %s: %w", layer.ID, e)
				}
				if f == SVG {
					b.f("<clipPath id=\"text-clip-%d\"><rect x=\"%s\" y=\"%s\" width=\"%s\" height=\"%s\"/></clipPath><g aria-label=\"%s\" clip-path=\"url(#text-clip-%d)\"><g transform=\"translate(%s %s)\">\n", i, number(g.x), number(g.y), number(g.w), number(g.h), escape(op.Characters), i, number(g.x), number(g.y))
				} else {
					b.f("<svg %s xmlns=\"http://www.w3.org/2000/svg\" role=\"img\" aria-label=\"%s\" viewBox=\"0 0 %s %s\" style=\"%s\">\n", tag, escape(op.Characters), number(g.w), number(g.h), escape(positioned(g)+"overflow:hidden;"))
				}
				if e = svgShapedText(ctx, &b, paragraph); e != nil {
					return e
				}
				if f == SVG {
					b.add("</g></g>\n")
				} else {
					b.add("</svg>\n")
				}
				break
			}
			fit, err := textFit(op, g, o.Fonts)
			if err != nil {
				return fmt.Errorf("text node %s: %w", layer.ID, err)
			}
			if op.Characters == "" {
				break
			}
			font := cssFamily(op.FontFamily)
			if f == SVG {
				b.f("<clipPath id=\"clip-%d\"><rect x=\"%s\" y=\"%s\" width=\"%s\" height=\"%s\"/></clipPath>\n", i, number(g.x), number(g.y), number(g.w), number(g.h))
				b.f("<text xml:space=\"preserve\" aria-label=\"%s\" style=\"%s\" font-size=\"%s\" fill=\"%s\" fill-opacity=\"%s\" clip-path=\"url(#clip-%d)\">", escape(op.Characters), escape("font-family:"+font), number(fit.FontSize), color(op.ARGB), alpha(op.ARGB), i)
				for row, line := range fit.Lines {
					y := g.y + math.Ceil(fit.FontSize*1.12) + float64(row)*math.Ceil(fit.FontSize*1.23)
					b.f("<tspan x=\"%s\" y=\"%s\">%s</tspan>", number(g.x), number(y), escape(line))
				}
				b.add("</text>\n")
			} else {
				style := positioned(g) + "overflow:hidden;white-space:pre;font-family:" + font + ";font-size:" + number(fit.FontSize) + "px;line-height:" + number(math.Ceil(fit.FontSize*1.23)) + "px;color:" + cssColor(op.ARGB) + ";"
				b.f("<div %s aria-label=\"%s\" style=\"%s\">", tag, escape(op.Characters), escape(style))
				b.add(escape(strings.Join(fit.Lines, "\n")))
				b.add("</div>\n")
			}
		default:
			return ErrUnsupported
		}
		if f == SVG {
			b.add("</g>\n")
		}
		if b.err != nil {
			return b.err
		}
	}
	if f == SVG {
		b.add("</svg>\n")
	} else {
		b.add("</main></body></html>\n")
	}
	if b.err != nil {
		return b.err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	n, err := w.Write(b.b.Bytes())
	if err == nil && n != b.b.Len() {
		err = io.ErrShortWrite
	}
	return err
}
