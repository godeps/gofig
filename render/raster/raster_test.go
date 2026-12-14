package raster

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"path/filepath"
	"testing"

	"github.com/godeps/gofig"
	"github.com/godeps/gofig/render"
	"github.com/godeps/gofig/render/fontfallback"
)

func shape(op render.Operation, x, y, w, h float32, argb uint32) render.Draw {
	return render.Draw{Op: op, Transform: [6]float32{1, 0, x, 0, 1, y}, Width: w, Height: h, ARGB: argb}
}

func TestSolidAlphaAndClip(t *testing.T) {
	r := &Renderer{}
	f := render.Frame{Width: 32, Height: 32, BackgroundARGB: 0xffffffff, Draws: []render.Draw{
		shape(render.BeginClip, 4, 4, 16, 16, 0),
		shape(render.Rectangle, 0, 0, 32, 32, 0x80ff0000),
		{Op: render.EndGroup},
		shape(render.Ellipse, 8, 8, 8, 8, 0xff0000ff),
	}}
	im, err := r.Raster(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	if c := im.RGBAAt(1, 1); c != (color.RGBA{255, 255, 255, 255}) {
		t.Fatal("clip", c)
	}
	if c := im.RGBAAt(5, 5); c.R != 255 || c.G < 126 || c.G > 128 || c.B < 126 || c.B > 128 || c.A != 255 {
		t.Fatal("alpha", c)
	}
	if c := im.RGBAAt(12, 12); c != (color.RGBA{0, 0, 255, 255}) {
		t.Fatal("ellipse", c)
	}
	f.Draws[1].Gradient = &render.Gradient{Kind: render.GradientLinear, Stops: []render.GradientStop{{Position: 0, ARGB: 0xff000000}, {Position: 1, ARGB: 0xffffffff}}}
	if b, err := r.PNG(t.Context(), f); !errors.Is(err, ErrUnsupported) || b != nil {
		t.Fatalf("unsupported returned bytes or wrong error: %v", err)
	}
}

func TestImageAndText(t *testing.T) {
	font, err := filepath.Abs("../../testdata/fonts/InterVariable.ttf")
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := fontfallback.Open(font)
	if err != nil {
		t.Fatal(err)
	}
	src := image.NewRGBA(image.Rect(0, 0, 16, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 16; x++ {
			src.SetRGBA(x, y, color.RGBA{0, 255, 0, 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, src); err != nil {
		t.Fatal(err)
	}
	imageOp := shape(render.Image, 0, 0, 32, 32, 0xffffffff)
	imageOp.Encoded = b.Bytes()
	imageOp.ImageFit = render.ImageContain
	textOp := shape(render.Text, 0, 32, 128, 32, 0xff000000)
	textOp.FontFamily = "Inter"
	textOp.FontSize = 14
	textOp.Characters = "Editable"
	f := render.Frame{Width: 128, Height: 64, BackgroundARGB: 0xffffffff, Draws: []render.Draw{imageOp, textOp}}
	r := &Renderer{Fonts: catalog}
	data, err := r.PNG(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	im, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if _, g, _, _ := im.At(16, 16).RGBA(); g != 65535 {
		t.Fatal("image center")
	}
	if r, g, b, _ := im.At(16, 1).RGBA(); r != 65535 || g != 65535 || b != 65535 {
		t.Fatal("contain background")
	}
	var dark int
	for y := 32; y < 64; y++ {
		for x := 0; x < 128; x++ {
			r, _, _, _ := im.At(x, y).RGBA()
			if r < 32768 {
				dark++
			}
		}
	}
	if dark == 0 {
		t.Fatal("text was not drawn")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if p, e := r.PNG(ctx, f); !errors.Is(e, context.Canceled) || p != nil {
		t.Fatal("cancel", e)
	}
}

func TestProjectedFIG(t *testing.T) {
	ctx := t.Context()
	d, err := fig.New(ctx, "page")
	if err != nil {
		t.Fatal(err)
	}
	id, err := d.AddLayer(ctx, fig.LayerSpec{Parent: d.Pages()[0], Kind: "RECTANGLE", Name: "red", Bounds: fig.Bounds{Width: 32, Height: 32}, Solid: &fig.Color{R: 1, A: 1}})
	if err != nil {
		t.Fatal(err)
	}
	var src bytes.Buffer
	if err = d.Write(ctx, &src); err != nil {
		t.Fatal(err)
	}
	d, err = fig.Open(ctx, bytes.NewReader(src.Bytes()), int64(src.Len()))
	if err != nil {
		t.Fatal(err)
	}
	frame, err := d.Preview(ctx, id, fig.Viewport{Bounds: fig.Bounds{Width: 32, Height: 32}, Width: 32, Height: 32})
	if err != nil {
		t.Fatal(err)
	}
	im, err := (&Renderer{}).Raster(ctx, frame)
	if err != nil {
		t.Fatalf("%v; draws=%+v", err, frame.Draws)
	}
	if c := im.RGBAAt(16, 16); c != (color.RGBA{255, 0, 0, 255}) {
		t.Fatal(c)
	}
}

func TestOpacityGroupAndRoundedRect(t *testing.T) {
	f := render.Frame{Width: 40, Height: 40, BackgroundARGB: 0xffffffff, Draws: []render.Draw{
		{Op: render.BeginOpacityGroup, ARGB: 0x80000000},
		shape(render.Rectangle, 4, 4, 24, 24, 0xffff0000),
		shape(render.Rectangle, 12, 12, 24, 24, 0xffff0000),
		{Op: render.EndGroup},
		shape(render.Rectangle, 0, 0, 8, 8, 0xff0000ff),
	}}
	f.Draws[4].Radius = 4
	im, err := (&Renderer{}).Raster(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	a, b := im.RGBAAt(16, 16), im.RGBAAt(20, 8)
	if a != b || a.R != 255 || a.G < 126 || a.G > 128 {
		t.Fatal("group alpha applied per child", a, b)
	}
	if im.RGBAAt(0, 0).B != 255 || im.RGBAAt(0, 0).R < 200 || im.RGBAAt(4, 4).R != 0 {
		t.Fatal("rounded corners not visible")
	}
}

func TestExplicitPixelSnap(t *testing.T) {
	f := render.Frame{Width: 32, Height: 32, BackgroundARGB: 0xffffffff, Draws: []render.Draw{
		shape(render.Rectangle, 2.4, 3.6, 10.4, 12.4, 0xffff0000),
	}}
	if _, err := (&Renderer{}).PNG(t.Context(), f); !errors.Is(err, ErrUnsupported) {
		t.Fatal("default must reject fractional rect", err)
	}
	r := &Renderer{PixelSnap: true}
	im, err := r.Raster(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	if im.RGBAAt(2, 4).R != 255 || im.RGBAAt(2, 4).G != 0 || im.RGBAAt(12, 4).G != 255 {
		t.Fatal("pixel snapping differs")
	}
	s, err := NewTileSession(r, 64)
	if err != nil {
		t.Fatal(err)
	}
	if u, err := s.Render(t.Context(), f); err != nil || !u.Full {
		t.Fatal(u, err)
	}
	if u, err := s.Render(t.Context(), f); err != nil || !u.Full {
		t.Fatal("fractional geometry must not use tiles", u, err)
	}
}
