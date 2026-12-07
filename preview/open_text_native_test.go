//go:build gofig_native && cgo

package preview

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/render"
)

func TestOpenRemeasuresArchivedAutoTextWithinItsParent(t *testing.T) {
	ctx := t.Context()
	input, err := os.ReadFile("../testdata/fixtures/gold-preview.fig")
	if err != nil {
		t.Fatal(err)
	}
	a, err := codec.OpenArchive(bytes.NewReader(input), int64(len(input)))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := codec.OpenDocument(ctx, a)
	if err != nil {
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
	view := NewLayoutView(doc, r)
	// The original agent's document-open layout, with the same bundled Inter bytes.
	for _, tc := range []struct {
		id               string
		stored, width, x float32
	}{
		{"1:3476", 444, 421, 350.5}, {"1:3482", 119, 113, 791.5}, {"1:3488", 628, 593, 338.5},
	} {
		id, _ := codec.ParseID(tc.id)
		source, _ := doc.Node(id)
		if source.Width != tc.stored {
			t.Fatalf("%s no longer has its imported width", tc.id)
		}
		n, err := view.Node(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		m, _, err := view.WorldTransform(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if n.Width != tc.width || m[2] != tc.x {
			t.Fatalf("%s: width/x=%g/%g, want %g/%g", id, n.Width, m[2], tc.width, tc.x)
		}
		f, err := view.SelectionFrame(ctx, []codec.ID{id}, Viewport{Bounds: codec.Bounds{X: m[2], Y: m[5], Width: n.Width, Height: n.Height}, Width: int(n.Width), Height: int(n.Height)})
		if err != nil {
			t.Fatal(err)
		}
		if len(f.Draws) != 1 || f.Draws[0].Op != render.Text {
			t.Fatalf("%s retained text outline for superseded metrics", id)
		}
		original, _ := doc.Node(id)
		if original.Width != source.Width {
			t.Fatalf("%s open mutated the source", id)
		}
	}
}
