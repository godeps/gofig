package codec

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"image"
	"io"
	"maps"
)

// ImageLayout positions original pixels without resampling or modifying the source.
// Fit is cover (default), contain, stretch or crop. Focus is a normalized source
// point centered when possible in cover mode. Crop is normalized x,y,width,height.
type ImageLayout struct {
	Fit   string
	Focus *[2]float32
	Crop  *[4]float32
}

func (l ImageLayout) paint(ctx context.Context, data []byte, w, h float32) (LayerPaint, error) {
	var zero LayerPaint
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if len(data) > maxImageBytes || !finite(w) || !finite(h) || w <= 0 || h <= 0 {
		return zero, errors.New("invalid image bounds")
	}
	p := LayerPaint{Paint: Paint{Kind: "IMAGE", Opacity: 1, Visible: true, ImageMode: "FILL"}, ImageData: data}
	if l.Focus != nil && l.Fit != "" && l.Fit != "cover" || l.Crop != nil && l.Fit != "crop" {
		return zero, errors.New("incompatible image layout parameters")
	}
	switch l.Fit {
	case "", "cover":
		if l.Focus == nil {
			return p, nil
		}
		if !unitInterval(l.Focus[0]) || !unitInterval(l.Focus[1]) {
			return zero, errors.New("invalid focus")
		}
		src, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return zero, err
		}
		ratio := float64(w) * float64(src.Height) / (float64(h) * float64(src.Width))
		cw, ch := float32(min(1, ratio)), float32(min(1, 1/ratio))
		x, y := min(1-cw, max(0, l.Focus[0]-cw/2)), min(1-ch, max(0, l.Focus[1]-ch/2))
		p.ImageMode, p.ImageTransform = "CROP", &[6]float32{cw, 0, x, 0, ch, y}
	case "contain":
		p.ImageMode = "FIT"
	case "stretch":
		p.ImageMode, p.ImageTransform = "CROP", &[6]float32{1, 0, 0, 0, 1, 0}
	case "crop":
		if l.Crop == nil {
			return zero, errors.New("missing image crop")
		}
		x, y, cw, ch := l.Crop[0], l.Crop[1], l.Crop[2], l.Crop[3]
		if !unitInterval(x) || !unitInterval(y) || !unitInterval(cw) || !unitInterval(ch) || cw == 0 || ch == 0 || x+cw > 1 || y+ch > 1 {
			return zero, errors.New("invalid image crop")
		}
		p.ImageMode, p.ImageTransform = "CROP", &[6]float32{cw, 0, x, 0, ch, y}
	default:
		return zero, errors.New("unknown image fit")
	}
	return p, nil
}

// SetImageLayout replaces a rectangle's fills with one editable image paint.
func (d *Document) SetImageLayout(ctx context.Context, id ID, data []byte, l ImageLayout) error {
	n := d.mutableNode(id)
	if n == nil || n.Kind != "RECTANGLE" {
		return errors.New("image replacement requires a rectangle")
	}
	paint, err := l.paint(ctx, data, n.Width, n.Height)
	if err != nil {
		return err
	}
	assets := make(map[string][]byte)
	record, err := d.createdPaintRecord(ctx, paint, assets)
	if err != nil {
		return err
	}
	if err = d.setFillPaints(ctx, n, []any{record}); err != nil {
		return err
	}
	d.keepCreatedImages(assets)
	return nil
}

// WritePrunedImages is opt-in for controlled documents whose images are used
// only in layer paints. Candidates are exact prior image IDs. Preserve shared
// resources and all other members. Use Write for opaque third-party archives.
func (d *Document) WritePrunedImages(ctx context.Context, out io.Writer, candidates []string) error {
	if len(candidates) == 0 {
		return d.Write(ctx, out)
	}
	if !bytes.Equal(d.canvas.Schema, defaultSchema) {
		return errors.New("cannot prune unknown schema")
	}
	drop := map[string]bool{}
	for _, id := range candidates {
		b, e := hex.DecodeString(id)
		if e != nil || len(b) != 20 || hex.EncodeToString(b) != id {
			return errors.New("invalid image identifier")
		}
		drop["images/"+id] = true
	}
	resolver := NewStyleResolver(d)
	for _, id := range d.Nodes() {
		if err := ctx.Err(); err != nil {
			return err
		}
		for _, stroke := range []bool{false, true} {
			paints, e := resolver.Paints(ctx, id, stroke)
			if e != nil {
				return e
			}
			for _, p := range paints {
				delete(drop, "images/"+p.ImageHash)
			}
		}
	}
	if len(drop) == 0 {
		return d.Write(ctx, out)
	}
	copyDoc := *d
	copyDoc.assets = maps.Clone(d.assets)
	for name := range drop {
		delete(copyDoc.assets, name)
	}
	if d.archive != nil && d.archive.zip != nil {
		a := *d.archive
		a.zip = &zip.Reader{Comment: d.archive.zip.Comment}
		for _, m := range d.archive.zip.File {
			if !drop[m.Name] {
				a.zip.File = append(a.zip.File, m)
			}
		}
		copyDoc.archive = &a
	}
	copyDoc.edited = true
	return copyDoc.Write(ctx, out)
}
