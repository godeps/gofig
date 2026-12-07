//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"encoding/base64"
	"encoding/json/jsontext"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/render"
)

// The published worker saved this document and exported the 15 parent frames
// after reopening it. Both references include each target at its true local
// position, so a selected-layer export cannot conceal the wrong translation.
func TestNonframeAffineSceneRoundTrip(t *testing.T) {
	const root = "testdata/nonframe-affine"
	font, err := filepath.Abs("../testdata/fonts/InterVariable.ttf")
	if err != nil {
		t.Fatal(err)
	}
	r, err := render.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	backend := Native{Renderer: r, Font: "Inter"}
	open := func(path string) *nativeSession {
		t.Helper()
		sess, hello, e := backend.Open(t.Context(), Spec{RunID: "affine", InputPath: path, OutputDir: t.TempDir(), MaxSteps: 64})
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(sess.Close)
		s := sess.(*nativeSession)
		if s.pageBlock != nil || strings.Contains(hello.Instructions, "read-only") {
			t.Fatalf("affine page admission: %v", s.pageBlock)
		}
		return s
	}
	readPNG := func(data []byte) image.Image {
		t.Helper()
		im, e := png.Decode(bytes.NewReader(data))
		if e != nil {
			t.Fatal(e)
		}
		return im
	}
	type card struct {
		id, target codec.ID
		x, y       int
		affine     [6]float32
	}
	s := open(root + "/source.fig")
	cards := map[string]card{}
	for _, id := range s.doc.Nodes() {
		n, _ := s.doc.Node(id)
		if n.Kind != "FRAME" || len(n.Children) != 1 {
			continue
		}
		for i, kind := range []string{"RECTANGLE", "TEXT", "VECTOR", "GROUP", "INSTANCE"} {
			for j, mode := range []string{"scale", "rotate", "flip"} {
				if n.Name != kind+"-"+mode {
					continue
				}
				target, _ := s.doc.Node(n.Children[0])
				if _, ok := target.SceneAffineTransform(); !ok {
					t.Fatalf("fixture has no source affine matrix on %s", n.Name)
				}
				cards[n.Name] = card{id, target.ID, 128 * i, 100 * j, target.Transform}
			}
		}
	}
	if len(cards) != 15 {
		t.Fatalf("expected 15 archived layers, got %d", len(cards))
	}
	compare := func(s *nativeSession, golden string) {
		t.Helper()
		b, e := os.ReadFile(root + "/" + golden + ".png")
		if e != nil {
			t.Fatal(e)
		}
		atlas := readPNG(b)
		for name, c := range cards {
			reply := nativeCall(t, s, Command{Action: "tool", Name: "export_image", Args: jsontext.Value(fmt.Sprintf(`{"ids":[%q],"scale":1}`, c.id))})
			b, e = base64.StdEncoding.DecodeString(reply.Image.Base64)
			if e != nil {
				t.Fatal(e)
			}
			actual := readPNG(b)
			if actual.Bounds() != image.Rect(0, 0, 128, 100) {
				t.Fatalf("%s: %v", name, actual.Bounds())
			}
			sum, peak := affinePixelError(actual, atlas, image.Pt(c.x, c.y))
			// CanvasKit and native Skia can use adjacent coverage values at curved edges.
			if sum > 128*100*4/25 || peak > 12 {
				t.Errorf("%s/%s sums %d max %d", golden, name, sum, peak)
			}
		}
		image := nativeCall(t, s, Command{Action: "preview"}).Image
		if image == nil {
			t.Fatal("missing mandatory review image")
		}
		review, err := base64.StdEncoding.DecodeString(image.Base64)
		if err != nil {
			t.Fatal(err)
		}
		ref, err := os.ReadFile(root + "/" + golden + "-review.png")
		if err != nil {
			t.Fatal(err)
		}
		got, want := readPNG(review), readPNG(ref)
		if got.Bounds() != want.Bounds() {
			t.Fatalf("%s page dimensions %v, want %v", golden, got.Bounds(), want.Bounds())
		}
		if _, peak := affinePixelError(got, want, want.Bounds().Min); peak > 1 {
			t.Errorf("%s page channel error %d", golden, peak)
		}

	}
	save := func(s *nativeSession) string {
		t.Helper()
		r := nativeCall(t, s, Command{Action: "finalize"})
		return filepath.Join(s.spec.OutputDir, r.Output.Path)
	}
	// These are exports of the individual physical layer, taken independently
	// from the parent-frame goldens. A centered world-space crop produces a
	// different image for both rotations and reflections.
	selectionBytes, err := os.ReadFile(root + "/selection.png")
	if err != nil {
		t.Fatal(err)
	}
	selections := readPNG(selectionBytes)
	sizes := [5][3]image.Point{
		{{42, 28}, {49, 40}, {49, 40}},
		{{54, 18}, {57, 35}, {57, 35}},
		{{45, 27}, {52, 40}, {52, 40}},
		{{100, 100}, {127, 127}, {127, 127}},
		{{43, 25}, {49, 38}, {58, 38}},
	}
	for name, c := range cards {
		i, j := c.x/128, c.y/100
		cmd := Command{Action: "tool", Name: "export_image", Args: jsontext.Value(fmt.Sprintf(`{"ids":[%q],"scale":1}`, c.target))}
		reply := nativeCall(t, s, cmd)
		data, e := base64.StdEncoding.DecodeString(reply.Image.Base64)
		if e != nil {
			t.Fatal(e)
		}
		actual := readPNG(data)
		if actual.Bounds().Size() != sizes[i][j] {
			t.Fatalf("%s selected dimensions %v, want %v", name, actual.Bounds().Size(), sizes[i][j])
		}
		_, peak := affinePixelError(actual, selections, image.Pt(i*128, j*128))
		if peak > 2 {
			t.Errorf("%s individual PNG premultiplied channel error %d", name, peak)
		}
	}
	compare(s, "original")
	id := cards["RECTANGLE-scale"].target
	nativeCall(t, s, Command{Action: "tool", Name: "update_node", Args: jsontext.Value(fmt.Sprintf(`{"id":%q,"name":"Renamed only"}`, id))})
	compare(s, "original")
	s = open(save(s))
	for name, c := range cards {
		n, _ := s.doc.Node(c.target)
		if n.Transform != c.affine {
			t.Fatalf("renaming changed source matrix of %s", name)
		}
		nativeCall(t, s, Command{Action: "tool", Name: "update_node", Args: jsontext.Value(fmt.Sprintf(`{"id":%q,"x":61,"y":37}`, c.target))})
	}
	compare(s, "moved")
	s = open(save(s))
	for name, c := range cards {
		n, _ := s.doc.Node(c.target)
		expected := [6]float32{1, 0, 61, 0, 1, 37}
		// Matrices decoded from the same published worker's move and finalize.
		if strings.HasSuffix(name, "-rotate") {
			expected = [6]float32{.9486833, -.31622776, 61, .31622776, .9486833, 37}
		}
		if strings.HasSuffix(name, "-flip") {
			expected = [6]float32{-.9486833, .3162278, 61, .3162278, .9486833, 37}
		}
		for i, value := range n.Transform {
			if math.Abs(float64(value-expected[i])) > 1e-6 {
				t.Fatalf("%s edited matrix %v, want %v", name, n.Transform, expected)
			}
		}
	}
	compare(s, "moved")
}

// affinePixelError compares an encoded export to its region in the published reference.
func affinePixelError(actual, want image.Image, offset image.Point) (sum, peak int) {
	for y := 0; y < actual.Bounds().Dy(); y++ {
		for x := 0; x < actual.Bounds().Dx(); x++ {
			a := color.RGBAModel.Convert(actual.At(x, y)).(color.RGBA)
			b := color.RGBAModel.Convert(want.At(x+offset.X, y+offset.Y)).(color.RGBA)
			for _, d := range [4]int{int(a.R) - int(b.R), int(a.G) - int(b.G), int(a.B) - int(b.B), int(a.A) - int(b.A)} {
				if d < 0 {
					d = -d
				}
				sum += d
				peak = max(peak, d)
			}
		}
	}
	return sum, peak
}
