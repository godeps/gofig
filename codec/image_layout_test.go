package codec

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func TestImageLayoutRoundTrip(t *testing.T) {
	ctx := t.Context()
	d, e := NewDocument(ctx, "test")
	if e != nil {
		t.Fatal(e)
	}
	var data bytes.Buffer
	im := image.NewRGBA(image.Rect(0, 0, 20, 10))
	im.Set(0, 0, color.White)
	if e = png.Encode(&data, im); e != nil {
		t.Fatal(e)
	}
	spec := LayerSpec{Kind: "RECTANGLE", Parent: d.Pages()[0], Name: "background", Bounds: Bounds{Width: 100, Height: 100}, Image: data.Bytes()}
	id, e := d.AddLayer(ctx, spec)
	if e != nil {
		t.Fatal(e)
	}
	other, e := d.AddLayer(ctx, spec)
	if e != nil {
		t.Fatal(e)
	}
	old := d.ImageIDs()
	round := func(d *Document) *Document {
		var b bytes.Buffer
		if e := d.WritePrunedImages(ctx, &b, old); e != nil {
			t.Fatal(e)
		}
		a, e := OpenArchive(bytes.NewReader(b.Bytes()), int64(b.Len()))
		if e != nil {
			t.Fatal(e)
		}
		saved, e := OpenDocument(ctx, a)
		if e != nil {
			t.Fatal(e)
		}
		return saved
	}
	d = round(d)
	data.Reset()
	im.Set(0, 0, color.Black)
	if e = png.Encode(&data, im); e != nil {
		t.Fatal(e)
	}
	for _, c := range []struct {
		layout ImageLayout
		mode   string
		matrix [6]float32
	}{
		{ImageLayout{Fit: "contain"}, "FIT", [6]float32{}},
		{ImageLayout{Fit: "cover"}, "FILL", [6]float32{}},
		{ImageLayout{Fit: "stretch"}, "CROP", [6]float32{1, 0, 0, 0, 1, 0}},
		{ImageLayout{Fit: "cover", Focus: &[2]float32{1, .5}}, "CROP", [6]float32{.5, 0, .5, 0, 1, 0}},
		{ImageLayout{Fit: "crop", Crop: &[4]float32{.1, .2, .7, .5}}, "CROP", [6]float32{.7, 0, .1, 0, .5, .2}},
	} {
		if e = d.SetImageLayout(ctx, id, data.Bytes(), c.layout); e != nil {
			t.Fatal(e)
		}
		d = round(d)
		if len(d.ImageIDs()) != 2 {
			t.Fatal("shared source lost")
		}
		f, e := d.Fills(ctx, id)
		if e != nil || len(f) != 1 || f[0].ImageMode != c.mode || c.mode == "CROP" && (f[0].ImageTransform == nil || *f[0].ImageTransform != c.matrix) {
			t.Fatalf("%+v %v", f, e)
		}
	}
	if e = d.Delete(ctx, other); e != nil {
		t.Fatal(e)
	}
	d = round(d)
	if len(d.ImageIDs()) != 1 || d.ImageIDs()[0] == old[0] {
		t.Fatal("unused image retained")
	}
	for _, l := range []ImageLayout{{Fit: "crop"}, {Fit: "other"}, {Fit: "crop", Crop: &[4]float32{0, 0, 2, 1}}, {Fit: "stretch", Focus: &[2]float32{}}, {Focus: &[2]float32{-1, 0}}} {
		if d.SetImageLayout(ctx, id, data.Bytes(), l) == nil {
			t.Fatal("accepted invalid layout")
		}
	}
}
