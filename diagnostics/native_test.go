package diagnostics

import (
	"path/filepath"
	"testing"

	"github.com/godeps/gofig/design"
	"github.com/godeps/gofig/render/fontfallback"
)

func TestAnalyzeNativeReadOnly(t *testing.T) {
	ctx := t.Context()
	d, err := design.New("page")
	if err != nil {
		t.Fatal(err)
	}
	page := d.Pages()[0].ID
	frame, err := d.Add(design.Node{Parent: page, Type: "FRAME", Width: 100, Height: 50})
	if err != nil {
		t.Fatal(err)
	}
	id, err := d.Add(design.Node{Parent: frame, Type: "TEXT", X: 90, Width: 20, Height: 10, Text: "Text too long", Font: "Inter", FontStyle: "Regular", FontSize: 12})
	if err != nil {
		t.Fatal(err)
	}
	font, err := filepath.Abs("../testdata/fonts/InterVariable.ttf")
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := fontfallback.Open(font)
	if err != nil {
		t.Fatal(err)
	}
	before, err := d.Revision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r, err := AnalyzeNative(ctx, d, Options{Fonts: catalog, MinFontSize: 14})
	if err != nil {
		t.Fatal(err)
	}
	codes := map[string]bool{}
	for _, f := range r.Findings {
		if f.NodeID == id {
			codes[f.Code] = true
		}
	}
	for _, code := range []string{"outside_parent", "small_text", "text_overflow"} {
		if !codes[code] {
			t.Fatal("missing", code, r)
		}
	}
	if r.CheckedNodes != 2 || r.SkippedText != 0 {
		t.Fatal(r)
	}
	after, err := d.Revision(ctx)
	if err != nil || before != after {
		t.Fatal("diagnostic changed document", err)
	}
	r, err = AnalyzeNative(ctx, d, Options{MaxFindings: 1, MinFontSize: 14})
	if err != nil || !r.Truncated || r.SkippedText != 1 || len(r.Findings) != 1 {
		t.Fatal(r, err)
	}
}
