package scene_test

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"path/filepath"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/design"
	"github.com/godeps/gofig/design/figadapter"
	"github.com/godeps/gofig/design/scene"
	"github.com/godeps/gofig/preview"
	"github.com/godeps/gofig/render"
	"github.com/godeps/gofig/render/fontfallback"
	"github.com/godeps/gofig/render/raster"
	"github.com/godeps/gofig/render/textshape"
)

func sample(t testing.TB) (*design.Document, string, preview.Viewport) {
	t.Helper()
	d, err := design.New("Page")
	if err != nil {
		t.Fatal(err)
	}
	add := func(n design.Node) string {
		t.Helper()
		id, e := d.Add(n)
		if e != nil {
			t.Fatal(e)
		}
		return id
	}
	page := d.Pages()[0].ID
	frame := add(design.Node{Parent: page, Type: "FRAME", X: 10, Y: 12, Width: 230, Height: 180, Fill: &design.Color{R: .8, G: .9, B: 1, A: 1}})
	group := add(design.Node{Parent: frame, Type: "GROUP", X: 5, Y: 8, Width: 200, Height: 160})
	add(design.Node{Parent: group, Type: "RECTANGLE", X: 3, Y: 4, Width: 100, Height: 70, Fill: &design.Color{R: 1, A: .5}})
	add(design.Node{Parent: group, Type: "ELLIPSE", X: 30, Y: 20, Width: 60, Height: 50, Fill: &design.Color{B: 1, A: .75}})
	add(design.Node{Parent: group, Type: "TEXT", X: 0, Y: 90, Width: 200, Height: 40, Font: "Inter", FontStyle: "Regular", FontSize: 18, Text: "Editable native text"})
	im := image.NewRGBA(image.Rect(0, 0, 16, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 16; x++ {
			im.SetRGBA(x, y, color.RGBA{R: uint8(x * 16), G: 150, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	asset, err := d.AddAsset(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	add(design.Node{Parent: group, Type: "RECTANGLE", X: 110, Y: 5, Width: 70, Height: 65, Image: asset})
	return d, frame, preview.Viewport{Bounds: codec.Bounds{Width: 260, Height: 210}, Width: 260, Height: 210}
}

func reference(ctx context.Context, d *design.Document, id string, v preview.Viewport, r *render.Renderer) (render.Frame, error) {
	model, report, e := figadapter.Project(ctx, d, false)
	if e != nil {
		return render.Frame{}, e
	}
	mapped, ok := report.ResolveNativeID(id)
	if !ok {
		return render.Frame{}, errors.New("missing mapped node")
	}
	node, e := codec.ParseID(mapped)
	if e != nil {
		return render.Frame{}, e
	}
	return preview.NewLayoutView(model, r).SelectionFrame(ctx, []codec.ID{node}, v)
}

func TestDirectScenePurePixelParity(t *testing.T) {
	d, id, v := sample(t)
	s, e := scene.Project(t.Context(), d, id, v)
	if e != nil {
		t.Fatal(e)
	}
	if len(s.Layers) != 5 || len(s.Layers) != len(s.Frame.Draws) {
		t.Fatal("unexpected draws", len(s.Layers))
	}
	f, e := reference(t.Context(), d, id, v, nil)
	if e != nil {
		t.Fatal(e)
	}
	path, e := filepath.Abs("../../testdata/fonts/InterVariable.ttf")
	if e != nil {
		t.Fatal(e)
	}
	catalog, e := fontfallback.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	r := &raster.Renderer{Fonts: catalog}
	direct, e := r.PNG(t.Context(), s.Frame)
	if e != nil {
		t.Fatal(e)
	}
	old, e := r.PNG(t.Context(), f)
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(direct, old) {
		t.Fatal("direct and FIG projected pure PNGs differ")
	}
	// The selected child keeps parent coordinates without repainting ancestors.
	child := d.Children(id)[0]
	selected, e := scene.Project(t.Context(), d, child.ID, v)
	if e != nil {
		t.Fatal(e)
	}
	f, e = reference(t.Context(), d, child.ID, v, nil)
	if e != nil {
		t.Fatal(e)
	}
	direct, e = r.PNG(t.Context(), selected.Frame)
	if e != nil {
		t.Fatal(e)
	}
	old, e = r.PNG(t.Context(), f)
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(direct, old) {
		t.Fatal("subtree parity")
	}
}

func TestDirectSceneRejectsUnknownAndCanceled(t *testing.T) {
	d, id, v := sample(t)
	n, _ := d.Node(id)
	n.Extensions = map[string]jsontext.Value{"unknown": jsontext.Value("true")}
	if e := d.Update(n); e != nil {
		t.Fatal(e)
	}
	if s, e := scene.Project(t.Context(), d, id, v); !errors.Is(e, scene.ErrUnsupported) || len(s.Frame.Draws) != 0 {
		t.Fatal("unknown extension", e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := scene.Project(ctx, d, id, v); !errors.Is(e, context.Canceled) {
		t.Fatal("cancel", e)
	}
}

func benchmarkProjection(b *testing.B, direct bool) {
	d, e := design.New("Page")
	if e != nil {
		b.Fatal(e)
	}
	page := d.Pages()[0].ID
	for i := 0; i < 1000; i++ {
		_, e = d.Add(design.Node{Parent: page, Type: "RECTANGLE", Name: fmt.Sprint(i), X: float32(i % 40 * 4), Y: float32(i / 40 * 4), Width: 4, Height: 4, Fill: &design.Color{R: 1, A: 1}})
		if e != nil {
			b.Fatal(e)
		}
	}
	v := preview.Viewport{Bounds: codec.Bounds{Width: 200, Height: 200}, Width: 200, Height: 200}
	ctx := context.Background()
	if _, e := scene.Project(ctx, d, page, v); e != nil {
		b.Fatal(e)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var f render.Frame
		if direct {
			s, e := scene.Project(ctx, d, page, v)
			if e != nil {
				b.Fatal(e)
			}
			f = s.Frame
		} else {
			var e error
			f, e = reference(ctx, d, page, v, nil)
			if e != nil {
				b.Fatal(e)
			}
		}
		if len(f.Draws) != 1000 {
			b.Fatal("draw count", len(f.Draws))
		}
	}
}

func BenchmarkNativeDirectProjection(b *testing.B) { benchmarkProjection(b, true) }
func BenchmarkNativeFIGProjection(b *testing.B)    { benchmarkProjection(b, false) }

func TestNativeAppearanceSceneParity(t *testing.T) {
	ctx := t.Context()
	d, err := design.New("Page")
	if err != nil {
		t.Fatal(err)
	}
	page := d.Pages()[0].ID
	alpha := float32(.5)
	n := design.Node{Parent: page, Type: "FRAME", X: 10, Y: 10, Width: 50, Height: 50}
	if err := n.SetAppearance(design.Appearance{Opacity: &alpha, ClipContent: true}); err != nil {
		t.Fatal(err)
	}
	parent, err := d.Add(n)
	if err != nil {
		t.Fatal(err)
	}
	n = design.Node{Parent: parent, Type: "RECTANGLE", Width: 80, Height: 30, Fill: &design.Color{R: 1, A: 1}}
	if err := n.SetAppearance(design.Appearance{Radius: 5}); err != nil {
		t.Fatal(err)
	}
	child, err := d.Add(n)
	if err != nil {
		t.Fatal(err)
	}
	v := preview.Viewport{Bounds: codec.Bounds{Width: 100, Height: 100}, Width: 100, Height: 100}
	s, err := scene.Project(ctx, d, page, v)
	if err != nil {
		t.Fatal(err)
	}
	f, err := reference(ctx, d, page, v, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := &raster.Renderer{}
	a, err := r.PNG(ctx, s.Frame)
	if err != nil {
		t.Fatal(err)
	}
	b, err := r.PNG(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("direct appearance differs from FIG projection")
	}
	if err := d.SetAppearance(parent, design.Appearance{Hidden: true}); err != nil {
		t.Fatal(err)
	}
	s, err = scene.Project(ctx, d, child, v)
	if err != nil || len(s.Frame.Draws) != 0 {
		t.Fatal("hidden ancestor painted", err)
	}
}

func TestNativeRichTextRaster(t *testing.T) {
	d, err := design.New("Page")
	if err != nil {
		t.Fatal(err)
	}
	text := "Hello العربية"
	n := design.Node{Parent: d.Pages()[0].ID, Type: "TEXT", Width: 320, Height: 100, Text: text, Font: "Inter", FontStyle: "Regular", FontSize: 24}
	ty := design.Typography{Horizontal: "CENTER", Runs: []design.StyledTextRun{
		{End: len("Hello "), Font: "Inter", Size: 24, Weight: 400, Fill: design.Color{R: 1, A: 1}},
		{End: len(text), Font: "Noto Naskh Arabic", Size: 30, Weight: 400, Fill: design.Color{B: 1, A: 1}},
	}}
	if err = n.SetTypography(ty); err != nil {
		t.Fatal(err)
	}
	id, err := d.Add(n)
	if err != nil {
		t.Fatal(err)
	}
	s, err := scene.Project(t.Context(), d, id, preview.Viewport{Bounds: codec.Bounds{Width: 320, Height: 100}, Width: 320, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Frame.Draws) != 1 || len(s.Frame.Draws[0].TextRuns) != 2 {
		t.Fatal("missing styles")
	}
	a, _ := filepath.Abs("../../testdata/fonts/InterVariable.ttf")
	b, _ := filepath.Abs("../../testdata/fonts/NotoNaskhArabic-Regular.ttf")
	fonts, err := textshape.Open(a, b)
	if err != nil {
		t.Fatal(err)
	}
	r := &raster.Renderer{Shaping: fonts}
	encoded, err := r.PNG(t.Context(), s.Frame)
	if err != nil {
		t.Fatal(err)
	}
	im, err := png.Decode(bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	red, blue := 0, 0
	for y := 0; y < 100; y++ {
		for x := 0; x < 320; x++ {
			r, _, b, _ := im.At(x, y).RGBA()
			if r > b {
				red++
			}
			if b > r {
				blue++
			}
		}
	}
	if red < 20 || blue < 20 {
		t.Fatal("missing styled glyphs", red, blue)
	}
}

func TestNativeGridDirectSceneParity(t *testing.T) {
	d, err := design.New("Grid")
	if err != nil {
		t.Fatal(err)
	}
	n := design.Node{Type: "FRAME", Parent: d.Pages()[0].ID, Width: 200, Height: 100}
	if err = n.SetNativeLayout(design.NativeLayout{Grid: &design.Grid{Columns: []design.GridTrack{{Sizing: "FIXED", Value: 50}, {Sizing: "FLEX", Value: 1}}, Rows: []design.GridTrack{{Sizing: "FIXED", Value: 30}, {Sizing: "FIXED", Value: 30}}, ColumnGap: 10, RowGap: 10}}); err != nil {
		t.Fatal(err)
	}
	id, err := d.Add(n)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		n = design.Node{Type: "RECTANGLE", Parent: id, Width: 30, Height: 20, Fill: &design.Color{R: float32(i) / 2, B: 1, A: 1}}
		if i == 1 {
			if err = n.SetNativeLayout(design.NativeLayout{Cell: &design.GridCell{Column: 2, Row: 1}, Grow: 1, Stretch: true}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err = d.Add(n); err != nil {
			t.Fatal(err)
		}
	}
	viewport := preview.Viewport{Bounds: codec.Bounds{Width: 200, Height: 100}, Width: 200, Height: 100}
	s, err := scene.Project(t.Context(), d, id, viewport)
	if err != nil {
		t.Fatal(err)
	}
	f, err := reference(t.Context(), d, id, viewport, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := &raster.Renderer{}
	a, err := r.PNG(t.Context(), s.Frame)
	if err != nil {
		t.Fatal(err)
	}
	b, err := r.PNG(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("direct grid pixels differ from FIG")
	}
}
