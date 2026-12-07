//go:build gofig_native && cgo

package preview

import (
	"bytes"
	"image/png"
	"os"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/prepare"
	"github.com/godeps/gofig/render"
)

func TestNativeFramePreservesShearPixelsAcrossMoveAndReopen(t *testing.T) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("set GOFIG_TEST_FONT for native pixels")
	}
	r, err := render.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	ctx := t.Context()
	id := codec.ID{Local: 2}
	m := map[string]any{"m00": float32(1), "m01": float32(.5), "m02": float32(2), "m10": float32(0), "m11": float32(1), "m12": float32(2)}
	create := func() *codec.Document {
		return occurrenceTestDocument(t, nil, occurrenceTestLayer(2, 1, "FRAME", 2, 2, 8, 8, map[string]any{"transform": m, "fillPaints": occurrenceTestPaint(1, 0, 0, 1)}))
	}
	doc := create()
	if err := prepare.CheckCompatibility(ctx, doc); err == nil {
		t.Fatal("prepared rotation-only geometry accepted shear")
	}
	if err := prepare.CheckCompatibilityWithDrawing(ctx, doc, NewLayoutView(doc, r).CheckInstanceDrawing, id); err != nil {
		t.Fatal(err)
	}
	pixel := func(d *codec.Document, x int) []byte {
		t.Helper()
		f, e := Frame(ctx, d, id, Viewport{Bounds: codec.Bounds{Width: 20, Height: 14}, Width: 20, Height: 14})
		if e != nil {
			t.Fatal(e)
		}
		b, e := r.PNG(ctx, f)
		if e != nil {
			t.Fatal(e)
		}
		im, e := png.Decode(bytes.NewReader(b))
		if e != nil {
			t.Fatal(e)
		}
		_, green, _, _ := im.At(x, 8).RGBA()
		_, white, _, _ := im.At(x-8, 8).RGBA()
		if green != 0 || white != 65535 {
			t.Fatalf("incorrect shear at %d: green=%d white=%d", x, green, white)
		}
		return b
	}
	before := pixel(doc, 11)
	if err := doc.SetGeometry(ctx, id, codec.GeometryChange{X: new(float32(6))}); err != nil {
		t.Fatal(err)
	}
	after := pixel(doc, 15)
	if bytes.Equal(before, after) || !bytes.Equal(after, pixel(reopenEffectFixture(t, doc), 15)) {
		t.Fatal("moved shear did not survive reopen")
	}
	m["m00"] = float32(0)
	m["m01"] = float32(0)
	degenerate := create()
	if err := prepare.CheckCompatibilityWithDrawing(ctx, degenerate, NewLayoutView(degenerate, r).CheckInstanceDrawing, id); err == nil {
		t.Fatal("singular raw transformation accepted")
	}
}
