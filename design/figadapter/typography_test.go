package figadapter

import (
	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/design"
	"strings"
	"testing"
)

func TestNativeRichTextFIGExport(t *testing.T) {
	ctx := t.Context()
	d, err := design.New("Page")
	if err != nil {
		t.Fatal(err)
	}
	text := "Hello 😀 bold"
	n := design.Node{Parent: d.Pages()[0].ID, Type: "TEXT", Width: 300, Height: 90, Text: text, Font: "Inter", FontStyle: "Regular", FontSize: 24}
	format := design.Typography{Horizontal: "CENTER", Direction: "LTR", Runs: []design.StyledTextRun{
		{End: len("Hello 😀 "), Font: "Inter", Size: 24, Weight: 400, Fill: design.Color{R: 1, A: 1}},
		{End: len(text), Font: "Inter", Size: 28, Weight: 700, Fill: design.Color{B: 1, A: 1}},
	}}
	if err = n.SetTypography(format); err != nil {
		t.Fatal(err)
	}
	id, err := d.Add(n)
	if err != nil {
		t.Fatal(err)
	}
	f, r, err := Project(ctx, d, false)
	if err != nil || r.LossCount != 0 {
		t.Fatal(err, r)
	}
	f = reopenFIG(t, f)
	mapped, ok := r.ResolveNativeID(id)
	if !ok {
		t.Fatal("missing mapping")
	}
	k, err := codec.ParseID(mapped)
	if err != nil {
		t.Fatal(err)
	}
	source, _, err := f.TextData(ctx, k)
	if err != nil {
		t.Fatal(err)
	}
	ranges := codec.TextStyleRanges(text, source)
	if source["characters"] != text || len(ranges) != 2 || ranges[0].End != codec.TextUTF16Length("Hello 😀 ") || ranges[1].End != codec.TextUTF16Length(text) || ranges[0].StyleID == ranges[1].StyleID {
		t.Fatal("inline text lost", ranges)
	}
	imported, ir, err := Import(ctx, f, strings.Repeat("ab", 32), false)
	if err != nil || ir.LossCount != 0 {
		t.Fatal("strict authored rich text import", err, ir)
	}
	layer, ok := imported.Node(ir.IDMapping[k.String()])
	if !ok {
		t.Fatal("missing imported layer")
	}
	ty, err := layer.Typography()
	if err != nil {
		t.Fatal(err)
	}
	if layer.Text != text || ty.Horizontal != "CENTER" || ty.Direction != "LTR" || len(ty.Runs) != 2 || ty.Runs[0].End != len("Hello 😀 ") || ty.Runs[1].Weight != 700 || ty.Runs[1].Fill.B != 1 {
		t.Fatal("inline typography not preserved", ty)
	}
	if _, r, err := Project(ctx, imported, false); err != nil || r.LossCount != 0 {
		t.Fatal("re-export failed", err, r)
	}
}

func TestStrictFIGRejectsUnmappedTextFeatures(t *testing.T) {
	d, e := design.New("Page")
	if e != nil {
		t.Fatal(e)
	}
	n := design.Node{Parent: d.Pages()[0].ID, Type: "TEXT", Width: 100, Height: 50, Text: "x", Font: "Inter", FontStyle: "Regular", FontSize: 20}
	ty := design.Typography{Runs: []design.StyledTextRun{{End: 1, Font: "Inter", Size: 20, Weight: 400, Fill: design.Color{A: 1}, Features: map[string]bool{"ZZZZ": true}}}}
	if e = n.SetTypography(ty); e != nil {
		t.Fatal(e)
	}
	if _, e = d.Add(n); e != nil {
		t.Fatal(e)
	}
	if f, _, e := Project(t.Context(), d, false); e == nil || f != nil {
		t.Fatal("unknown feature silently lost")
	}
}

func TestNativeSimpleTypographyFIGRoundTrip(t *testing.T) {
	d, e := design.New("Page")
	if e != nil {
		t.Fatal(e)
	}
	n := design.Node{Parent: d.Pages()[0].ID, Type: "TEXT", Width: 200, Height: 70, Text: "office", Font: "Inter", FontStyle: "Regular", FontSize: 20}
	ty := design.Typography{Horizontal: "RIGHT", LineHeight: 30, LetterSpacing: 1, Features: map[string]bool{"liga": false}, Axes: map[string]float32{"wght": 650}}
	if e = n.SetTypography(ty); e != nil {
		t.Fatal(e)
	}
	id, e := d.Add(n)
	if e != nil {
		t.Fatal(e)
	}
	f, r, e := Project(t.Context(), d, false)
	if e != nil {
		t.Fatal(e, r)
	}
	f = reopenFIG(t, f)
	mapped, _ := r.ResolveNativeID(id)
	imported, ir, e := Import(t.Context(), f, strings.Repeat("cf", 32), false)
	if e != nil {
		t.Fatal(e, ir)
	}
	layer, ok := imported.Node(ir.IDMapping[mapped])
	if !ok {
		t.Fatal("missing layer")
	}
	got, e := layer.Typography()
	if e != nil || got.Horizontal != "RIGHT" || got.LineHeight != 30 || got.LetterSpacing != 1 || got.Axes["wght"] != 650 {
		t.Fatal(got, e)
	}
	if enabled, ok := got.Features["liga"]; !ok || enabled {
		t.Fatal("feature not preserved", got)
	}
}
