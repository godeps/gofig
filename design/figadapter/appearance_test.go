package figadapter

import (
	"bytes"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/design"
)

func TestIndependentAppearanceFIGRoundTrip(t *testing.T) {
	ctx := t.Context()
	d, e := design.New("Page")
	if e != nil {
		t.Fatal(e)
	}
	page := d.Pages()[0].ID
	opacity := float32(.5)
	n := design.Node{Parent: page, Type: "FRAME", Width: 100, Height: 100, Name: "frame"}
	if e = n.SetAppearance(design.Appearance{Opacity: &opacity, ClipContent: true}); e != nil {
		t.Fatal(e)
	}
	frame, e := d.Add(n)
	if e != nil {
		t.Fatal(e)
	}
	n = design.Node{Parent: frame, Type: "RECTANGLE", Width: 40, Height: 30, Name: "rounded", Fill: &design.Color{R: 1, A: 1}}
	if e = n.SetAppearance(design.Appearance{Radius: 8, Hidden: true}); e != nil {
		t.Fatal(e)
	}
	rounded, e := d.Add(n)
	if e != nil {
		t.Fatal(e)
	}
	var raw bytes.Buffer
	if e = png.Encode(&raw, image.NewRGBA(image.Rect(0, 0, 20, 10))); e != nil {
		t.Fatal(e)
	}
	asset, e := d.AddAsset(raw.Bytes())
	if e != nil {
		t.Fatal(e)
	}
	n = design.Node{Parent: frame, Type: "RECTANGLE", Name: "bitmap", Width: 60, Height: 60, Image: asset}
	if e = n.SetAppearance(design.Appearance{ImageMode: "contain"}); e != nil {
		t.Fatal(e)
	}
	bitmap, e := d.Add(n)
	if e != nil {
		t.Fatal(e)
	}
	f, report, e := Project(ctx, d, false)
	if e != nil || report.LossCount != 0 {
		t.Fatal(e, report)
	}
	f = reopenFIG(t, f)
	id := func(key string) codec.ID {
		mapped, ok := report.ResolveNativeID(key)
		if !ok {
			t.Fatal("mapping missing")
		}
		id, e := codec.ParseID(mapped)
		if e != nil {
			t.Fatal(e)
		}
		return id
	}
	got, ok := f.Node(id(frame))
	if !ok || got.Opacity != .5 || !got.ClipsContent {
		t.Fatal("frame attributes lost", got)
	}
	got, ok = f.Node(id(rounded))
	if !ok || got.Visible || got.Radius != 8 {
		t.Fatal("rounded attributes lost", got)
	}
	fills, e := f.Fills(ctx, id(bitmap))
	if e != nil || len(fills) != 1 || fills[0].ImageMode != "FIT" {
		t.Fatal("bitmap fit lost", fills, e)
	}
	imported, ir, e := Import(ctx, f, strings.Repeat("ab", 32), false)
	if e != nil || ir.LossCount != 0 {
		t.Fatal("strict authored round trip", e, ir)
	}
	gotNative, ok := imported.Node(ir.IDMapping[id(frame).String()])
	if !ok {
		t.Fatal("imported frame missing")
	}
	a, e := gotNative.Appearance()
	if e != nil || a.Opacity == nil || *a.Opacity != .5 || !a.ClipContent {
		t.Fatal("imported frame appearance", a, e)
	}
	gotNative, ok = imported.Node(ir.IDMapping[id(bitmap).String()])
	if !ok {
		t.Fatal("bitmap missing")
	}
	a, e = gotNative.Appearance()
	if e != nil || a.ImageMode != "contain" {
		t.Fatal("imported bitmap appearance", a, e)
	}
}

func TestNativeCropStrictRoundTrip(t *testing.T) {
	ctx := t.Context()
	d, e := design.New("Page")
	if e != nil {
		t.Fatal(e)
	}
	var raw bytes.Buffer
	if e = png.Encode(&raw, image.NewRGBA(image.Rect(0, 0, 20, 10))); e != nil {
		t.Fatal(e)
	}
	asset, e := d.AddAsset(raw.Bytes())
	if e != nil {
		t.Fatal(e)
	}
	n := design.Node{Parent: d.Pages()[0].ID, Type: "RECTANGLE", Width: 40, Height: 40, Image: asset}
	crop := [4]float32{.25, 0, .5, 1}
	if e = n.SetAppearance(design.Appearance{ImageMode: "crop", Crop: &crop}); e != nil {
		t.Fatal(e)
	}
	id, e := d.Add(n)
	if e != nil {
		t.Fatal(e)
	}
	f, r, e := Project(ctx, d, false)
	if e != nil {
		t.Fatal(e, r)
	}
	f = reopenFIG(t, f)
	imported, ir, e := Import(ctx, f, strings.Repeat("cd", 32), false)
	if e != nil {
		t.Fatal("strict crop import", e, ir)
	}
	figID, _ := r.ResolveNativeID(id)
	got, ok := imported.Node(ir.IDMapping[figID])
	if !ok {
		t.Fatal("missing crop node")
	}
	a, e := got.Appearance()
	if e != nil || a.ImageMode != "crop" || a.Crop == nil || *a.Crop != crop {
		t.Fatal("crop lost", a, e)
	}
}
