// Package scene projects independently editable GoFig documents directly into
// the shared rendering frame without creating a FIG codec document.
package scene

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/design"
	"github.com/godeps/gofig/preview"
	"github.com/godeps/gofig/render"
	"golang.org/x/text/unicode/bidi"
)

var ErrUnsupported = errors.New("gofig direct scene: unsupported native semantics")

// Layer identifies the original editable record for one drawing operation.
type Layer struct {
	ID       string
	Name     string
	SourceID string // original authored record for a component occurrence
}

// Scene retains stable native IDs alongside a backend-independent frame.
// Layers and Frame.Draws have the same length and order.
type Scene struct {
	Frame  render.Frame
	Layers []Layer
}

func finite(n float32) bool { return !math.IsNaN(float64(n)) && !math.IsInf(float64(n), 0) }

func validViewport(v preview.Viewport) bool {
	return v.Width > 0 && v.Height > 0 && v.Width <= 4096 && v.Height <= 4096 &&
		int64(v.Width)*int64(v.Height) <= 16<<20 &&
		finite(v.Bounds.X) && finite(v.Bounds.Y) && finite(v.Bounds.Width) && finite(v.Bounds.Height) &&
		v.Bounds.Width > 0 && v.Bounds.Height > 0
}

func rgba(c *design.Color) uint32 {
	if c == nil {
		return 0xff000000
	}
	channel := func(v float32) uint32 { return uint32(math.Round(float64(v * 255))) }
	return channel(c.A)<<24 | channel(c.R)<<16 | channel(c.G)<<8 | channel(c.B)
}

func supported(n design.Node) error {
	for k := range n.Extensions {
		if k != "figOrigin" && k != design.AppearanceExtension && k != design.LayoutExtension && k != design.TypographyExtension && k != design.PaintExtension && k != design.VectorExtension {
			return fmt.Errorf("%w: node %s extension %s", ErrUnsupported, n.ID, k)
		}
	}
	if n.Type == "GROUP" && n.Fill != nil {
		return fmt.Errorf("%w: group fill on %s", ErrUnsupported, n.ID)
	}
	if n.Type == "TEXT" {
		// The independent v1 model represents only family/style and size.
		// Reject named optical and unknown styles instead of guessing.
		switch strings.ToLower(strings.TrimSpace(n.FontStyle)) {
		case "regular", "normal", "thin", "extra light", "extralight", "ultra light", "ultralight", "light", "medium", "semi bold", "semibold", "demi bold", "demibold", "bold", "extra bold", "extrabold", "ultra bold", "ultrabold", "black", "heavy", "italic", "oblique", "regular italic", "medium italic", "bold italic", "semibold italic", "semi bold italic", "light italic":
		default:
			return fmt.Errorf("%w: font style %q on %s", ErrUnsupported, n.FontStyle, n.ID)
		}
	}
	return nil
}

// Project validates the native document and projects a selected page or layer
// in page coordinates. It follows sibling order and parent translations,
// preserves original bitmap bytes, and rejects source-backed or unknown
// drawing semantics. Use the FIG adapter for compatibility-backed documents.
// No font resolution or rasterization is performed here.
func Project(ctx context.Context, d *design.Document, id string, v preview.Viewport) (Scene, error) {
	var result Scene
	if d == nil || !validViewport(v) {
		return result, errors.New("invalid scene document or viewport")
	}
	if d.HasCompatibility() {
		return result, fmt.Errorf("%w: FIG compatibility-backed document", ErrUnsupported)
	}
	view, err := d.ResolveNative(ctx)
	if err != nil {
		return result, err
	}
	n, ok := view.Node(id)
	if !ok {
		return result, errors.New("native node not found")
	}
	// Reproduce the selected node's full parent translation, without
	// painting its ancestors or unrelated siblings.
	result.Frame = render.Frame{Width: v.Width, Height: v.Height, BackgroundARGB: 0xffffffff}
	var px, py float32
	for p := n.Parent; p != ""; {
		if err := ctx.Err(); err != nil {
			return Scene{}, err
		}
		ancestor, ok := view.Node(p)
		if !ok {
			return Scene{}, errors.New("missing ancestor")
		}
		if err := supported(ancestor); err != nil {
			return Scene{}, err
		}
		appearance, err := ancestor.Appearance()
		if err != nil {
			return Scene{}, err
		}
		if appearance.Hidden || appearance.Opacity != nil && *appearance.Opacity == 0 {
			return result, nil
		}
		px += ancestor.X
		py += ancestor.Y
		p = ancestor.Parent
	}
	xs, ys := float32(v.Width)/v.Bounds.Width, float32(v.Height)/v.Bounds.Height
	if !finite(xs) || !finite(ys) {
		return result, errors.New("invalid viewport scale")
	}
	images := map[string][]byte{}
	var assetBytes int64
	appendDraw := func(n design.Node, draw render.Draw) error {
		if len(result.Layers) >= 200000 {
			return errors.New("scene draw limit exceeded")
		}
		result.Frame.Draws = append(result.Frame.Draws, draw)
		result.Layers = append(result.Layers, Layer{ID: n.ID, Name: n.Name, SourceID: view.SourceID(n.ID)})
		return nil
	}
	var walk func(design.Node, float32, float32) error
	walk = func(n design.Node, x, y float32) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := supported(n); err != nil {
			return err
		}
		appearance, err := n.Appearance()
		if err != nil {
			return err
		}
		if appearance.Hidden || appearance.Opacity != nil && *appearance.Opacity == 0 {
			return nil
		}
		x += n.X
		y += n.Y
		draw := render.Draw{Width: n.Width, Height: n.Height, Transform: [6]float32{xs, 0, x*xs - v.Bounds.X*xs, 0, ys, y*ys - v.Bounds.Y*ys}}
		isolate := appearance.Opacity != nil && *appearance.Opacity < 1
		if isolate {
			if err := appendDraw(n, render.Draw{Op: render.BeginOpacityGroup, ARGB: rgba(&design.Color{A: *appearance.Opacity})}); err != nil {
				return err
			}
		}
		switch n.Type {
		case "PAGE", "GROUP":
		case "FRAME", "RECTANGLE":
			if n.Image != "" {
				draw.Op = render.Image
				draw.ARGB = 0xff000000
				raw, ok := images[n.Image]
				if !ok {
					raw, ok = d.Asset(n.Image)
					if !ok {
						return errors.New("missing image asset")
					}
					assetBytes += int64(len(raw))
					if assetBytes > 160<<20 {
						return errors.New("scene image budget exceeded")
					}
					images[n.Image] = raw
				}
				draw.Encoded = raw
				switch appearance.ImageMode {
				case "contain":
					draw.ImageFit = render.ImageContain
				case "stretch":
					draw.ImageCrop = &[6]float32{1, 0, 0, 0, 1, 0}
				case "crop":
					c := appearance.Crop
					draw.ImageCrop = &[6]float32{c[2], 0, c[0], 0, c[3], c[1]}
				}
			} else if n.Fill != nil {
				draw.Op = render.Rectangle
				draw.Radius = appearance.Radius
				draw.ARGB = rgba(n.Fill)
			}
		case "ELLIPSE":
			if n.Fill != nil {
				draw.Op = render.Ellipse
				draw.ARGB = rgba(n.Fill)
			}
		case "VECTOR":
			v, e := n.Vector()
			if e != nil {
				return e
			}
			_, paths, e := codec.AuthoredVectorGeometry(ctx, v.CodecNetwork(n.Width, n.Height))
			if e != nil {
				return e
			}
			if len(paths) != 1 {
				return ErrUnsupported
			}
			draw.Op, draw.Encoded, draw.EvenOdd = render.Path, paths[0].Commands, paths[0].WindingRule == "EVENODD"
			if n.Fill != nil {
				draw.ARGB = rgba(n.Fill)
			}
		case "TEXT":
			draw.Op = render.Text
			draw.ARGB = rgba(n.Fill)
			draw.Characters = n.Text
			draw.FontFamily = n.Font
			draw.FontSize = n.FontSize
			weight, italic := codec.RecordedFontFace(n.Font, n.FontStyle, nil)
			draw.FontWeight = uint16(weight)
			draw.FontItalic = italic
			draw.TextAlign = "LEFT"
			draw.TextValign = "TOP"
			draw.Decoration = "NONE"
			draw.TextRTL = rightToLeft(n.Text)
			if n.Extensions[design.TypographyExtension] != nil {
				t, err := n.Typography()
				if err != nil {
					return err
				}
				if err = t.ApplyTypography(&draw); err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("%w: node kind %s", ErrUnsupported, n.Type)
		}
		if draw.Op != 0 && draw.ARGB>>24 != 0 {
			if err := appendDraw(n, draw); err != nil {
				return err
			}
		}
		if n.Extensions[design.PaintExtension] != nil {
			style, e := n.PaintStyle()
			if e != nil {
				return e
			}
			base := draw
			switch n.Type {
			case "RECTANGLE", "FRAME":
				base.Op = render.Rectangle
				base.Radius = appearance.Radius
			case "ELLIPSE":
				base.Op = render.Ellipse
			}
			for _, paint := range style.Fills {
				if paint.Hidden || paint.Opacity != nil && *paint.Opacity == 0 {
					continue
				}
				d := paint.DrawPaint(base)
				if d.ARGB>>24 != 0 {
					if e := appendDraw(n, d); e != nil {
						return e
					}
				}
			}
			if s := style.Stroke; s != nil && s.Color.A > 0 {
				d := base
				d.ARGB = rgba(&s.Color)
				d.StrokeWidth = s.Width
				d.StrokeAlign = s.Align
				d.StrokeJoin = "MITER"
				d.ShadowStroke = true
				if e := appendDraw(n, d); e != nil {
					return e
				}
			}
		}
		children := view.Children(n.ID)
		clip := appearance.ClipContent && len(children) > 0
		if clip {
			if err := appendDraw(n, render.Draw{Op: render.BeginClip, Transform: draw.Transform, Width: n.Width, Height: n.Height}); err != nil {
				return err
			}
		}
		for _, child := range children {
			if err := walk(child, x, y); err != nil {
				return err
			}
		}
		if clip {
			if err := appendDraw(n, render.Draw{Op: render.EndGroup}); err != nil {
				return err
			}
		}
		if isolate {
			if err := appendDraw(n, render.Draw{Op: render.EndGroup}); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(n, px, py); err != nil {
		return Scene{}, err
	}
	if err := result.Frame.Validate(ctx); err != nil {
		return Scene{}, err
	}
	return result, nil
}

// Match the existing FIG projection's first-strong direction.
func rightToLeft(text string) bool {
	for _, r := range text {
		prop, _ := bidi.LookupRune(r)
		switch prop.Class() {
		case bidi.R, bidi.AL:
			return true
		case bidi.L:
			return false
		}
	}
	return false
}
