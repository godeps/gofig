package visualexport

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	imgcolor "image/color"
	"io"
	"math"
	"slices"
	"strings"

	"github.com/godeps/gofig/design/scene"
	"github.com/godeps/gofig/render"
	"github.com/godeps/gofig/render/textshape"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// A small bounded PDF writer for the independent native visual subset.
// There are no executable actions, links, attachments or embedded fonts.
// Shapes and glyph outlines are vector paths; bitmap fills use image XObjects.
type pdfFile struct {
	objects [][]byte
	bytes   int
}

func (p *pdfFile) reserve() int { p.objects = append(p.objects, nil); return len(p.objects) }
func (p *pdfFile) set(id int, b []byte) error {
	if id < 1 || id > len(p.objects) || p.objects[id-1] != nil {
		return errors.New("invalid PDF object")
	}
	if len(b) > maxOutput-p.bytes {
		return errors.New("PDF output byte budget exceeded")
	}
	p.objects[id-1] = b
	p.bytes += len(b)
	return nil
}
func (p *pdfFile) add(b []byte) (int, error) { id := p.reserve(); return id, p.set(id, b) }
func stream(dict string, data []byte) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "<< %s /Length %d >>\nstream\n", dict, len(data))
	b.Write(data)
	b.WriteString("\nendstream")
	return b.Bytes()
}
func (p *pdfFile) write(ctx context.Context, w io.Writer) error {
	var b builder
	b.add("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	offsets := []int{0}
	for i, obj := range p.objects {
		if err := ctx.Err(); err != nil {
			return err
		}
		if obj == nil {
			return errors.New("unfilled PDF object")
		}
		offsets = append(offsets, b.b.Len())
		b.f("%d 0 obj\n", i+1)
		b.add(string(obj))
		b.add("\nendobj\n")
	}
	xref := b.b.Len()
	b.f("xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, offset := range offsets[1:] {
		b.f("%010d 00000 n \n", offset)
	}
	b.f("trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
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
func pdfNum(v float64) string {
	if math.Abs(v) < .0000005 {
		return "0"
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.6f", v), "0"), ".")
}
func pdfRect(b *builder, g geometry) {
	b.f("%s %s %s %s re\n", pdfNum(g.x), pdfNum(g.y), pdfNum(g.w), pdfNum(g.h))
}
func pdfEllipse(b *builder, g geometry) {
	x, y := g.x+g.w/2, g.y+g.h/2
	rx, ry := g.w/2, g.h/2
	const k = .5522847498307936
	b.f("%s %s m\n", pdfNum(x+rx), pdfNum(y))
	cubic := func(x1, y1, x2, y2, x3, y3 float64) {
		b.f("%s %s %s %s %s %s c\n", pdfNum(x1), pdfNum(y1), pdfNum(x2), pdfNum(y2), pdfNum(x3), pdfNum(y3))
	}
	cubic(x+rx, y+k*ry, x+k*rx, y+ry, x, y+ry)
	cubic(x-k*rx, y+ry, x-rx, y+k*ry, x-rx, y)
	cubic(x-rx, y-k*ry, x-k*rx, y-ry, x, y-ry)
	cubic(x+k*rx, y-ry, x+rx, y-k*ry, x+rx, y)
	b.add("h\n")
}
func pdfRounded(b *builder, g geometry, rx, ry float64) {
	if rx <= 0 || ry <= 0 {
		pdfRect(b, g)
		return
	}
	x, y, r, bt := g.x, g.y, g.x+g.w, g.y+g.h
	const k = .5522847498307936
	move := func(a, c float64) { b.f("%s %s m\n", pdfNum(a), pdfNum(c)) }
	line := func(a, c float64) { b.f("%s %s l\n", pdfNum(a), pdfNum(c)) }
	cubic := func(a, c, d, e, f, h float64) {
		b.f("%s %s %s %s %s %s c\n", pdfNum(a), pdfNum(c), pdfNum(d), pdfNum(e), pdfNum(f), pdfNum(h))
	}
	move(x+rx, y)
	line(r-rx, y)
	cubic(r-rx+k*rx, y, r, y+ry-k*ry, r, y+ry)
	line(r, bt-ry)
	cubic(r, bt-ry+k*ry, r-rx+k*rx, bt, r-rx, bt)
	line(x+rx, bt)
	cubic(x+rx-k*rx, bt, x, bt-ry+k*ry, x, bt-ry)
	line(x, y+ry)
	cubic(x, y+ry-k*ry, x+rx-k*rx, y, x+rx, y)
	b.add("h\n")
}

func pdfGlyph(b *builder, origin fixed.Point26_6, segments sfnt.Segments) error {
	point := func(p fixed.Point26_6) (float64, float64) {
		return float64(origin.X+p.X) / 64, float64(origin.Y+p.Y) / 64
	}
	var x, y float64
	for _, seg := range segments {
		switch seg.Op {
		case sfnt.SegmentOpMoveTo:
			x, y = point(seg.Args[0])
			b.f("%s %s m\n", pdfNum(x), pdfNum(y))
		case sfnt.SegmentOpLineTo:
			x, y = point(seg.Args[0])
			b.f("%s %s l\n", pdfNum(x), pdfNum(y))
		case sfnt.SegmentOpQuadTo:
			qx, qy := point(seg.Args[0])
			ex, ey := point(seg.Args[1])
			c1x, c1y := x+2*(qx-x)/3, y+2*(qy-y)/3
			c2x, c2y := ex+2*(qx-ex)/3, ey+2*(qy-ey)/3
			b.f("%s %s %s %s %s %s c\n", pdfNum(c1x), pdfNum(c1y), pdfNum(c2x), pdfNum(c2y), pdfNum(ex), pdfNum(ey))
			x, y = ex, ey
		case sfnt.SegmentOpCubeTo:
			ax, ay := point(seg.Args[0])
			bx, by := point(seg.Args[1])
			ex, ey := point(seg.Args[2])
			b.f("%s %s %s %s %s %s c\n", pdfNum(ax), pdfNum(ay), pdfNum(bx), pdfNum(by), pdfNum(ex), pdfNum(ey))
			x, y = ex, ey
		default:
			return ErrUnsupported
		}
	}
	b.add("f\n")
	return b.err
}

type pdfImage struct{ id, w, h int }

func pdfBitmap(ctx context.Context, p *pdfFile, raw []byte, pixels *int64) (pdfImage, error) {
	var result pdfImage
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return result, err
	}
	count := int64(cfg.Width) * int64(cfg.Height)
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 8192 || cfg.Height > 8192 || count > 16<<20 || *pixels+count > 32<<20 {
		return result, errors.New("PDF decoded image budget exceeded")
	}
	*pixels += count
	im, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return result, err
	}
	bounds := im.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width != cfg.Width || height != cfg.Height {
		return result, errors.New("image dimensions changed")
	}
	var rgb, mask bytes.Buffer
	rw := zlib.NewWriter(&rgb)
	mw := zlib.NewWriter(&mask)
	defer rw.Close()
	defer mw.Close()
	rrow := make([]byte, width*3)
	mrow := make([]byte, width)
	opaque := true
	for y := 0; y < height; y++ {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		for x := 0; x < width; x++ {
			c := imgcolor.NRGBAModel.Convert(im.At(bounds.Min.X+x, bounds.Min.Y+y)).(imgcolor.NRGBA)
			rrow[x*3], rrow[x*3+1], rrow[x*3+2], mrow[x] = c.R, c.G, c.B, c.A
			if c.A != 255 {
				opaque = false
			}
		}
		if _, err := rw.Write(rrow); err != nil {
			return result, err
		}
		if _, err := mw.Write(mrow); err != nil {
			return result, err
		}
		if rgb.Len()+mask.Len() > maxOutput-p.bytes {
			return result, errors.New("PDF image byte budget exceeded")
		}
	}
	if err := rw.Close(); err != nil {
		return result, err
	}
	if err := mw.Close(); err != nil {
		return result, err
	}
	dict := fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /FlateDecode", width, height)
	if !opaque {
		id, err := p.add(stream(fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceGray /BitsPerComponent 8 /Filter /FlateDecode", width, height), mask.Bytes()))
		if err != nil {
			return result, err
		}
		dict += fmt.Sprintf(" /SMask %d 0 R", id)
	}
	id, err := p.add(stream(dict, rgb.Bytes()))
	return pdfImage{id: id, w: width, h: height}, err
}

type pdfDrawTarget struct {
	content     builder
	alphaUsed   map[uint8]bool
	imageUsed   map[int]bool
	formUsed    map[int]bool
	shadingUsed map[int]bool
	maskUsed    map[int]bool
}

func newPDFDrawTarget() *pdfDrawTarget {
	return &pdfDrawTarget{alphaUsed: map[uint8]bool{}, imageUsed: map[int]bool{}, formUsed: map[int]bool{}, shadingUsed: map[int]bool{}, maskUsed: map[int]bool{}}
}
func (t *pdfDrawTarget) resources(alphas map[uint8]int) string {
	var resources strings.Builder
	resources.WriteString("<< /ExtGState <<")
	var as []int
	for a := range t.alphaUsed {
		as = append(as, int(a))
	}
	slices.Sort(as)
	for _, a := range as {
		fmt.Fprintf(&resources, " /GS%d %d 0 R", a, alphas[uint8(a)])
	}
	var masks []int
	for id := range t.maskUsed {
		masks = append(masks, id)
	}
	slices.Sort(masks)
	for _, id := range masks {
		fmt.Fprintf(&resources, " /GM%d %d 0 R", id, id)
	}
	resources.WriteString(" >> /XObject <<")
	var images, forms []int
	for id := range t.imageUsed {
		images = append(images, id)
	}
	for id := range t.formUsed {
		forms = append(forms, id)
	}
	slices.Sort(images)
	slices.Sort(forms)
	for _, id := range images {
		fmt.Fprintf(&resources, " /Im%d %d 0 R", id, id)
	}
	for _, id := range forms {
		fmt.Fprintf(&resources, " /Fm%d %d 0 R", id, id)
	}
	resources.WriteString(" >> /Shading <<")
	var shadings []int
	for id := range t.shadingUsed {
		shadings = append(shadings, id)
	}
	slices.Sort(shadings)
	for _, id := range shadings {
		fmt.Fprintf(&resources, " /Sh%d %d 0 R", id, id)
	}
	resources.WriteString(" >> >>")
	return resources.String()
}

func writePDF(ctx context.Context, w io.Writer, s scene.Scene, o Options) error {
	p := &pdfFile{}
	for range 4 {
		p.reserve()
	}
	root := newPDFDrawTarget()
	target := root
	content := &target.content
	type groupState struct {
		parent  *pdfDrawTarget
		opacity bool
		alpha   uint8
	}
	var stack []groupState
	width, height := s.Frame.Width, s.Frame.Height
	content.f("q\n1 0 0 -1 0 %d cm\n", height)
	alphas := map[uint8]int{}
	images := map[[32]byte]pdfImage{}
	var pixels int64
	setColor := func(argb uint32) error {
		a := uint8(argb >> 24)
		id, ok := alphas[a]
		if !ok {
			var err error
			id, err = p.add([]byte(fmt.Sprintf("<< /Type /ExtGState /ca %s /CA %s >>", pdfNum(float64(a)/255), pdfNum(float64(a)/255))))
			if err != nil {
				return err
			}
			alphas[a] = id
		}
		target.alphaUsed[a] = true
		content.f("/GS%d gs\n%s %s %s rg\n", a, pdfNum(float64(uint8(argb>>16))/255), pdfNum(float64(uint8(argb>>8))/255), pdfNum(float64(uint8(argb))/255))
		return content.err
	}
	if err := setColor(s.Frame.BackgroundARGB); err != nil {
		return err
	}
	pdfRect(content, geometry{w: float64(width), h: float64(height)})
	content.add("f\n")
	for _, op := range s.Frame.Draws {
		// Count every live isolated form buffer as well as completed
		// objects, rather than allowing each nesting level its own limit.
		pending := p.bytes + content.b.Len()
		seen := map[*pdfDrawTarget]bool{target: true}
		for _, entry := range stack {
			if !seen[entry.parent] {
				pending += entry.parent.content.b.Len()
				seen[entry.parent] = true
			}
		}
		if pending > maxOutput {
			return errors.New("PDF output byte budget exceeded")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		switch op.Op {
		case render.BeginOpacityGroup:
			stack = append(stack, groupState{parent: target, opacity: true, alpha: uint8(op.ARGB >> 24)})
			target = newPDFDrawTarget()
			content = &target.content
			continue
		case render.BeginClip:
			g, e := box(op)
			if e != nil {
				return e
			}
			stack = append(stack, groupState{parent: target})
			content.add("q\n")
			pdfRect(content, g)
			content.add("W n\n")
			continue
		case render.EndGroup:
			if len(stack) == 0 {
				return ErrUnsupported
			}
			entry := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if entry.opacity {
				if content.err != nil {
					return content.err
				}
				// Form coordinates are page coordinates, transformed by
				// the parent's existing top-left page matrix. The group
				// is isolated, so alpha applies after child compositing.
				dict := fmt.Sprintf("/Type /XObject /Subtype /Form /FormType 1 /BBox [0 0 %d %d] /Group << /S /Transparency /CS /DeviceRGB /I true /K false >> /Resources %s", width, height, target.resources(alphas))
				id, e := p.add(stream(dict, content.b.Bytes()))
				if e != nil {
					return e
				}
				target = entry.parent
				content = &target.content
				target.formUsed[id] = true
				content.add("q\n")
				if e = setColor(uint32(entry.alpha) << 24); e != nil {
					return e
				}
				content.f("/Fm%d Do\nQ\n", id)
			} else {
				content.add("Q\n")
			}
			if content.err != nil {
				return content.err
			}
			continue
		}
		g, err := box(op)
		if err != nil {
			return err
		}
		if g.w == 0 || g.h == 0 {
			continue
		}
		switch op.Op {
		case render.Rectangle, render.Ellipse, render.Path:
			op, e := outlinedStroke(op)
			if e != nil {
				return e
			}
			if grad := op.Gradient; grad != nil {
				matrix, e := render.GradientToWorld(op)
				if e != nil {
					return e
				}
				shading, e := pdfShading(p, grad, false)
				if e != nil {
					return e
				}
				target.shadingUsed[shading] = true
				a := uint8(grad.Stops[0].ARGB >> 24)
				varying := false
				for _, stop := range grad.Stops {
					varying = varying || uint8(stop.ARGB>>24) != a
				}
				content.add("q\n")
				if varying {
					mask, e := pdfGradientMask(p, grad, matrix, width, height)
					if e != nil {
						return e
					}
					target.maskUsed[mask] = true
					content.f("/GM%d gs\n", mask)
				} else if e = setColor(uint32(a) << 24); e != nil {
					return e
				}
				if e = pdfPaintGeometry(ctx, content, op, g); e != nil {
					return e
				}
				if op.EvenOdd {
					content.add("W* n\n")
				} else {
					content.add("W n\n")
				}
				content.f("%s cm\n/Sh%d sh\nQ\n", pdfMatrix(matrix), shading)
			} else {
				if err := setColor(op.ARGB); err != nil {
					return err
				}
				if e = pdfPaintGeometry(ctx, content, op, g); e != nil {
					return e
				}
				if op.EvenOdd {
					content.add("f*\n")
				} else {
					content.add("f\n")
				}
			}
		case render.Image:
			if err := setColor(0xff000000); err != nil {
				return err
			}
			key := sha256.Sum256(op.Encoded)
			im, ok := images[key]
			if !ok {
				im, err = pdfBitmap(ctx, p, op.Encoded, &pixels)
				if err != nil {
					return err
				}
				images[key] = im
			}
			scale := math.Max(g.w/float64(im.w), g.h/float64(im.h))
			if op.ImageFit == render.ImageContain {
				scale = math.Min(g.w/float64(im.w), g.h/float64(im.h))
			}
			iw, ih := float64(im.w)*scale, float64(im.h)*scale
			x, y := g.x+(g.w-iw)/2, g.y+(g.h-ih)/2
			if op.ImageCrop != nil {
				bitmap, e := bitmapCrop(g, op.ImageCrop)
				if e != nil {
					return e
				}
				x, y, iw, ih = bitmap.x, bitmap.y, bitmap.w, bitmap.h
			}
			content.add("q\n")
			pdfRect(content, g)
			content.add("W n\n")
			target.imageUsed[im.id] = true
			content.f("%s 0 0 %s %s %s cm\n/Im%d Do\nQ\n", pdfNum(iw), pdfNum(-ih), pdfNum(x), pdfNum(y+ih), im.id)
		case render.Text:
			if o.Shaping != nil {
				if op.Characters == "" {
					continue
				}
				paragraph, e := shapedText(ctx, op, g, o.Shaping)
				if e != nil {
					return e
				}
				content.add("q\n")
				pdfRect(content, g)
				content.add("W n\n")
				content.f("1 0 0 1 %s %s cm\n", pdfNum(g.x), pdfNum(g.y))
				e = paragraph.WalkOutlines(ctx, func(argb uint32, commands []textshape.OutlineCommand) error {
					if err := setColor(argb); err != nil {
						return err
					}
					return pdfShapedPath(content, commands)
				})
				if e != nil {
					return e
				}
				content.add("Q\n")
				break
			}
			fit, err := textFit(op, g, o.Fonts)
			if err != nil {
				return err
			}
			if op.Characters == "" {
				continue
			}
			if err := setColor(op.ARGB); err != nil {
				return err
			}
			content.add("q\n")
			pdfRect(content, g)
			content.add("W n\n")
			for row, line := range fit.Lines {
				if line == "" {
					continue
				}
				y := g.y + math.Ceil(fit.FontSize*1.12) + float64(row)*math.Ceil(fit.FontSize*1.23)
				if math.Abs(g.x) > 1<<24 || math.Abs(y) > 1<<24 {
					return ErrUnsupported
				}
				dot := fixed.Point26_6{X: fixed.Int26_6(math.Round(g.x * 64)), Y: fixed.Int26_6(math.Round(y * 64))}
				_, err = o.Fonts.WalkLineOutlines(ctx, line, dot, fit.FontSize, op.FontFamily, func(origin fixed.Point26_6, segments sfnt.Segments) error {
					return pdfGlyph(content, origin, segments)
				})
				if err != nil {
					return err
				}
			}
			content.add("Q\n")
		default:
			return ErrUnsupported
		}
		if content.err != nil {
			return content.err
		}
	}
	content.add("Q\n")
	if content.err != nil {
		return content.err
	}
	if len(stack) != 0 || target != root {
		return ErrUnsupported
	}
	resources := root.resources(alphas)
	for i, b := range [][]byte{
		[]byte("<< /Type /Catalog /Pages 2 0 R >>"),
		[]byte("<< /Type /Pages /Kids [3 0 R] /Count 1 >>"),
		[]byte(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %d %d] /Resources %s /Contents 4 0 R >>", width, height, resources)),
		stream("", content.b.Bytes()),
	} {
		if err := p.set(i+1, b); err != nil {
			return err
		}
	}
	return p.write(ctx, w)
}
