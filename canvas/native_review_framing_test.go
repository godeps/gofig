//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"image/png"
	"path/filepath"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/render"
)

func TestNativePageReviewPinsOneArtboardAndIncludesDetachedPaint(t *testing.T) {
	ctx := t.Context()
	doc, err := codec.NewDocument(ctx, "Sheet")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	add := func(kind, name string, at codec.Bounds, color codec.Color) codec.ID {
		t.Helper()
		id, err := doc.AddLayer(ctx, codec.LayerSpec{Parent: page, Kind: kind, Name: name, Bounds: at, Solid: &color})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	frameID := add("FRAME", "Poster", codec.Bounds{X: 40, Y: 20, Width: 100, Height: 50}, codec.Color{B: 1, A: 1})
	sibling := add("RECTANGLE", "Stamp", codec.Bounds{X: 120, Y: 35, Width: 90, Height: 20}, codec.Color{R: 1, A: 1})
	hidden := add("FRAME", "Hidden", codec.Bounds{X: 300, Width: 400, Height: 200}, codec.Color{G: 1, A: 1})
	off := false
	if err := doc.SetGeometry(ctx, hidden, codec.GeometryChange{Visible: &off}); err != nil {
		t.Fatal(err)
	}
	font, err := filepath.Abs("../testdata/fonts/InterVariable.ttf")
	if err != nil {
		t.Fatal(err)
	}
	r, err := render.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	s := nativeSession{ctx: ctx, doc: doc, page: page, backend: Native{Renderer: r}, spec: Spec{SelectionIDs: []string{frameID.String(), sibling.String()}}}
	if err := s.selectPage(); err != nil || s.page != page || len(s.selection) != 2 {
		t.Fatalf("multi-selection: %v %+v", err, s.selection)
	}
	frame, view, err := s.buildFrame(8192)
	if err != nil || frame.Width != 100 || frame.Height != 50 || view.ID != frameID.String() || len(view.Canvases) != 1 || len(view.Detached) != 1 || view.Detached[0] != (nativePageLayer{sibling.String(), "Stamp", "RECTANGLE"}) {
		t.Fatalf("fixed framing: %+v %v", view, err)
	}
	encoded, err := r.ReviewPNG(ctx, frame)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	red, _, blue, _ := img.At(90, 25).RGBA()
	if red != 0xffff || blue != 0 {
		t.Fatal("overlapping part of detached sibling is missing")
	}
	red, _, blue, _ = img.At(10, 25).RGBA()
	if red != 0 || blue != 0xffff {
		t.Fatal("uncovered part of artboard was lost")
	}
	add("FRAME", "Second", codec.Bounds{X: 230, Y: 0, Width: 50, Height: 60}, codec.Color{G: 1, A: 1})
	s.revision++
	_, multi, err := s.buildFrame(1024)
	if err != nil || multi.ID != page.String() || len(multi.Canvases) != 2 || len(multi.Detached) != 0 || multi.Width != 240 || multi.Height != 70 {
		t.Fatalf("multi-artboard page: %+v %v", multi, err)
	}
}
