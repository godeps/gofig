//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"encoding/base64"
	"encoding/json/v2"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

// Identically framed 88×58 cards differ only in one wire effect. The PNGs
// are exports of this exact FIG from the released TypeScript worker.
func TestNativeArchivedEffectsAgainstPublishedExports(t *testing.T) {
	const root = "testdata/archived-effects"
	input, err := os.ReadFile(filepath.Join(root, "source.fig"))
	if err != nil {
		t.Fatal(err)
	}
	doc := openMutationFIG(t, input)
	f, err := filepath.Abs("../testdata/fonts/InterVariable.ttf")
	if err != nil {
		t.Fatal(err)
	}
	r, err := figrender.NewRenderer([]string{f})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	s := nativeSession{ctx: t.Context(), doc: doc, page: doc.Pages()[0], backend: Native{Renderer: r, Font: "Inter"}}
	refs := map[string]image.Image{}
	for _, name := range []string{"PLAIN", "NOISE", "NOISE_PARENT", "NOISE_ELLIPSE", "NOISE_HOLE", "FOREGROUND_BLUR", "BACKGROUND_BLUR"} {
		raw, err := os.ReadFile(filepath.Join(root, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		refs[name], err = png.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
	}
	snapshots := map[figcodec.ID]any{}
	check := func(reopened bool) {
		t.Helper()
		tested := 0
		for _, id := range s.doc.Nodes() {
			n, _ := s.doc.Node(id)
			if n.Kind != "FRAME" {
				continue
			}
			name := strings.TrimSuffix(n.Name, " edited")
			golden := "PLAIN"
			switch name {
			case "NOISE", "NOISE_PARENT", "NOISE_ELLIPSE", "NOISE_HOLE", "FOREGROUND_BLUR", "BACKGROUND_BLUR":
				golden = name
			case "FOREGROUND_PROGRESSIVE":
				golden = "FOREGROUND_BLUR"
			case "BACKGROUND_PROGRESSIVE":
				golden = "BACKGROUND_BLUR"
			case "REPEAT", "SYMMETRY", "GRAIN", "GLASS", "CUSTOM", "NOISE_LOW", "PLAIN":
			default:
				continue
			}
			args, _ := json.Marshal(map[string]any{"ids": []string{id.String()}, "scale": 1})
			reply, err := s.exportImage(args)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			data, err := base64.StdEncoding.DecodeString(reply.Image.Base64)
			if err != nil {
				t.Fatal(err)
			}
			got, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			want := refs[golden]
			if got.Bounds() != want.Bounds() {
				t.Fatalf("%s bounds %v, want %v", name, got.Bounds(), want.Bounds())
			}
			var peak, bad, total int
			for y := 0; y < got.Bounds().Dy(); y++ {
				for x := 0; x < got.Bounds().Dx(); x++ {
					a := color.NRGBAModel.Convert(got.At(x, y)).(color.NRGBA)
					b := color.NRGBAModel.Convert(want.At(x, y)).(color.NRGBA)
					for _, pair := range [][2]uint8{{a.R, b.R}, {a.G, b.G}, {a.B, b.B}, {a.A, b.A}} {
						delta := int(pair[0]) - int(pair[1])
						if delta < 0 {
							delta = -delta
						}
						peak = max(peak, delta)
						total += delta
						if delta > 1 {
							bad++
						}
					}
				}
			}
			if bad > 0 {
				t.Errorf("%s: %d channels exceed 1, max %d, sum abs %d", name, bad, peak, total)
			}
			tested++
			target := n.Children[1]
			if name == "NOISE_PARENT" {
				target = id
			}
			effects := reopenedDesignFields(t, s.doc, target)["effects"]
			if reopened && !reflect.DeepEqual(effects, snapshots[target]) {
				t.Fatalf("authored %s record changed after an edit/save/reopen", name)
			}
			snapshots[target] = effects
		}
		if tested != 15 {
			t.Fatalf("expected 15 rendered effect cards, got %d", tested)
		}
	}
	check(false)
	if !bytes.Equal(input, writeMutationFIG(t, &s)) {
		t.Fatal("export mutated the source FIG")
	}
	for _, id := range s.doc.Nodes() {
		n, _ := s.doc.Node(id)
		if n.Kind == "FRAME" {
			if err := s.doc.Rename(t.Context(), id, n.Name+" edited"); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	s.doc = writeReopenNativeJSXTest(t, s.doc)
	s.layout = nil
	check(true)
}
