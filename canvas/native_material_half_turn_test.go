//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"encoding/base64"
	"encoding/json/jsontext"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/godeps/gofig/render"
)

// material3.fig's Menu (50731:12313) lives on an internal component page.
// This public-page equivalent preserves its exact affine matrix, 138-byte
// icon outline, nested component placement, sizes and clips. A half-turn
// crops the isolated export away from the ink in the published worker.
func TestPublishedMaterialHalfTurnAndParent(t *testing.T) {
	const dir = "testdata/material-half-turn"
	font, err := filepath.Abs("../testdata/fonts/InterVariable.ttf")
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := render.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	backend := Native{Renderer: renderer, Font: "Inter"}
	open := func(path string) (Session, string) {
		t.Helper()
		out := t.TempDir()
		s, _, e := backend.Open(t.Context(), Spec{RunID: "material-menu", InputPath: path, OutputDir: out, MaxSteps: 12})
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(s.Close)
		return s, out
	}
	s, out := open(dir + "/menu.fig")
	getPNG := func(id string) image.Image {
		t.Helper()
		reply := nativeCall(t, s, Command{Action: "tool", Name: "export_image", Args: jsontext.Value(fmt.Sprintf(`{"ids":[%q],"scale":4}`, id))})
		raw, e := base64.StdEncoding.DecodeString(reply.Image.Base64)
		if e != nil {
			t.Fatal(e)
		}
		im, e := png.Decode(bytes.NewReader(raw))
		if e != nil {
			t.Fatal(e)
		}
		return im
	}
	check := func(phase string) {
		t.Helper()
		isolated := getPNG("1:8")
		if isolated.Bounds() != image.Rect(0, 0, 209, 209) {
			t.Errorf("%s isolated crop %v", phase, isolated.Bounds())
		}
		for y := 0; y < isolated.Bounds().Dy(); y++ {
			for x := 0; x < isolated.Bounds().Dx(); x++ {
				if _, _, _, alpha := isolated.At(x, y).RGBA(); alpha != 0 {
					t.Fatalf("%s: ink outside published selection crop at %d,%d", phase, x, y)
				}
			}
		}
		raw, e := os.ReadFile(dir + "/parent-" + phase + ".png")
		if e != nil {
			t.Fatal(e)
		}
		reference, e := png.Decode(bytes.NewReader(raw))
		if e != nil {
			t.Fatal(e)
		}
		actual := getPNG("1:7")
		if actual.Bounds() != reference.Bounds() {
			t.Fatalf("parent: %v vs %v", actual.Bounds(), reference.Bounds())
		}
		if _, peak := affinePixelError(actual, reference, image.Point{}); peak > 1 {
			t.Errorf("%s parent channel error %d", phase, peak)
		}
	}
	check("before")
	nativeCall(t, s, Command{Action: "tool", Name: "update_node", Args: jsontext.Value(`{"id":"1:8","x":73,"opacity":0.5}`)})
	check("after")
	nativeCall(t, s, Command{Action: "preview"})
	saved := nativeCall(t, s, Command{Action: "finalize"})
	s, _ = open(filepath.Join(out, saved.Output.Path))
	check("after")
}
