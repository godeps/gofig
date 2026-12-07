//go:build gofig_native && cgo

package preview

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/render"
)

func TestFigJamClipboardRendersAndKeepsEditableRecords(t *testing.T) {
	ctx := t.Context()
	html, err := os.ReadFile("../testdata/fixtures/clipboard/figjam-connectors.html")
	if err != nil {
		t.Fatal(err)
	}
	_, tail, ok := bytes.Cut(html, []byte("(figma)"))
	payload, _, end := bytes.Cut(tail, []byte("(/figma)"))
	if !ok || !end {
		t.Fatal("missing real clipboard source")
	}
	raw, err := base64.StdEncoding.DecodeString(string(payload))
	if err != nil {
		t.Fatal(err)
	}
	open := func(raw []byte) *codec.Document {
		t.Helper()
		a, err := codec.OpenArchive(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			t.Fatal(err)
		}
		d, err := codec.OpenDocument(ctx, a)
		if err != nil {
			t.Fatal(err)
		}
		return d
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
	doc := open(raw)
	type snapshot struct {
		png  []byte
		kind string
	}
	draw := func(doc *codec.Document) map[codec.ID]snapshot {
		t.Helper()
		result := make(map[codec.ID]snapshot)
		view := NewLayoutView(doc, r)
		for _, id := range doc.Nodes() {
			n, _ := doc.Node(id)
			if !slices.Contains([]string{"STICKY", "SHAPE_WITH_TEXT", "CONNECTOR"}, n.Kind) {
				continue
			}
			m, _, err := view.WorldTransform(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			w, h := int(n.Width)+40, int(n.Height)+40
			frame, err := view.SelectionFrame(ctx, []codec.ID{id}, Viewport{Bounds: codec.Bounds{X: m[2] - 20, Y: m[5] - 20, Width: float32(w), Height: float32(h)}, Width: w, Height: h})
			if err != nil || len(frame.Draws) == 0 {
				t.Fatalf("%s %s: %v", id, n.Kind, err)
			}
			data, err := r.ReviewPNG(ctx, frame)
			if err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			ink := 0
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					rr, gg, bb, _ := img.At(x, y).RGBA()
					if rr < 0xe000 || gg < 0xe000 || bb < 0xe000 {
						ink++
					}
				}
			}
			if ink < 150 {
				t.Fatalf("%s produced %d non-white pixels", id, ink)
			}
			result[id] = snapshot{data, n.Kind}
		}
		return result
	}
	before := draw(doc)
	if len(before) != 7 {
		t.Fatal("expected two notes, a shape and four labeled or arrowed connector variants")
	}
	id := codec.ID{Session: 2, Local: 71}
	opacity := float32(.83)
	if err := doc.SetGeometry(ctx, id, codec.GeometryChange{Opacity: &opacity}); err != nil {
		t.Fatal(err)
	}
	after := draw(doc)
	if bytes.Equal(before[id].png, after[id].png) {
		t.Fatal("edited sticky did not change")
	}
	var saved bytes.Buffer
	if err := doc.Write(ctx, &saved); err != nil {
		t.Fatal(err)
	}
	reopened := open(saved.Bytes())
	again := draw(reopened)
	for id, expected := range after {
		got := again[id]
		if got.kind != expected.kind || !bytes.Equal(expected.png, got.png) {
			t.Fatalf("%s did not round-trip", id)
		}
	}
}

func TestFigJamShapeTemplatesHaveDistinctOutlinesAndLabelAreas(t *testing.T) {
	kinds := []string{"SQUARE", "ELLIPSE", "DIAMOND", "TRIANGLE_UP", "TRIANGLE_DOWN", "ROUNDED_RECTANGLE", "PARALLELOGRAM_RIGHT", "PARALLELOGRAM_LEFT", "ENG_DATABASE", "ENG_QUEUE", "ENG_FILE", "ENG_FOLDER", "TRAPEZOID", "PREDEFINED_PROCESS", "SHIELD", "DOCUMENT_SINGLE", "DOCUMENT_MULTIPLE", "MANUAL_INPUT", "HEXAGON", "CHEVRON", "PENTAGON", "OCTAGON", "STAR", "PLUS", "ARROW_LEFT", "ARROW_RIGHT", "SUMMING_JUNCTION", "OR", "SPEECH_BUBBLE", "INTERNAL_STORAGE"}
	seen := map[string]string{}
	for _, kind := range kinds {
		shape, detail, err := jamShape(kind, 176, 120, 6)
		if err != nil || len(shape) == 0 {
			t.Fatalf("%s: %v", kind, err)
		}
		signature := string(shape) + string(detail)
		if prior, found := seen[signature]; found {
			t.Fatalf("%s duplicates %s", kind, prior)
		}
		seen[signature] = kind
		for _, size := range []float32{6, 64, 176, 320} {
			box := jamLabelBox(kind, size, size*.75)
			if box.Width < 0 || box.Height < 0 || box.X < 0 || box.Y < 0 || box.X+box.Width > size+.001 || box.Y+box.Height > size*.75+.001 {
				t.Fatalf("%s at %v: %+v", kind, size, box)
			}
		}
	}
}
