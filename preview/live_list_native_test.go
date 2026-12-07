//go:build gofig_native && cgo

package preview

import (
	"bytes"
	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/prepare"
	"github.com/godeps/gofig/render"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestEditableListMarkersWrapAndReopen(t *testing.T) {
	ctx := t.Context()
	font, _ := filepath.Abs("../testdata/fonts/InterVariable.ttf")
	if _, err := os.Stat(font); err != nil {
		t.Fatal(err)
	}
	r, err := render.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	doc, err := codec.NewDocument(ctx, "List")
	if err != nil {
		t.Fatal(err)
	}
	content := "Plain\nFirst\nAlpha\nRoman\nSecond\nA long bullet wraps beneath itself at this width\nEnd"
	id, err := doc.AddLayer(ctx, codec.LayerSpec{Parent: doc.Pages()[0], Kind: "TEXT", Name: "Notes", Bounds: codec.Bounds{Width: 190, Height: 240}, TextAutoResize: "HEIGHT", FontFamily: "Inter", FontStyle: "Regular", FontSize: 20, Solid: &codec.Color{A: 1}, Text: content})
	if err != nil {
		t.Fatal(err)
	}
	bold := float32(700)
	_, err = doc.SetCreatedInlineText(ctx, id, []codec.InlineTextRun{{Start: 6, End: 11, Style: codec.InlineTextStyle{Weight: &bold}}}, []codec.InlineTextParagraph{{}, {List: "ordered", Level: 1}, {List: "ordered", Level: 2}, {List: "ordered", Level: 3}, {List: "ordered", Level: 1}, {List: "unordered", Level: 2}, {}})
	if err != nil {
		t.Fatal(err)
	}
	check := func(d *codec.Document) []byte {
		t.Helper()
		if err := prepare.CheckCompatibilityFor(ctx, d, id); err != nil {
			t.Fatal(err)
		}
		view := NewLayoutView(d, r)
		node, _ := d.Node(id)
		node, err = view.MeasureTextSize(ctx, node)
		if err != nil {
			t.Fatal(err)
		}
		f, err := view.SelectionFrame(ctx, []codec.ID{id}, Viewport{Bounds: codec.Bounds{Width: 210, Height: 350}, Width: 210, Height: 350})
		if err != nil {
			t.Fatal(err)
		}
		var markers []string
		var lastY float32
		for _, d := range f.Draws {
			if len(d.TextRuns) == 0 && d.Characters != "" {
				markers = append(markers, d.Characters)
				if d.FontWeight != 700 {
					t.Fatalf("marker %q did not inherit group style", d.Characters)
				}
			}
			if d.Characters == "A long bullet wraps beneath itself at this width" && (d.Transform[2] != 60 || d.Height <= 45) {
				t.Fatalf("nested item failed to wrap within its indent: x=%g h=%g", d.Transform[2], d.Height)
			}
			if d.Characters == "End" {
				lastY = d.Transform[5] + d.Height
			}
		}
		if !reflect.DeepEqual(markers, []string{"1.", "a.", "i.", "2.", "•"}) || lastY != node.Height {
			t.Fatalf("markers=%q measured=%g final=%g", markers, node.Height, lastY)
		}
		output, err := r.ReviewPNG(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		return output
	}
	before := check(doc)
	var saved bytes.Buffer
	if err := doc.Write(ctx, &saved); err != nil {
		t.Fatal(err)
	}
	a, err := codec.OpenArchive(bytes.NewReader(saved.Bytes()), int64(saved.Len()))
	if err != nil {
		t.Fatal(err)
	}
	d, err := codec.OpenDocument(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if got := check(d); !bytes.Equal(before, got) {
		t.Fatal("saving the editable list changed its pixels")
	}
	n, _ := d.Node(id)
	if n.Text != content {
		t.Fatalf("marker became literal source text %q", n.Text)
	}
}
