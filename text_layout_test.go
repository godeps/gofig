package fig

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/godeps/gofig/render/fontfallback"
	"github.com/godeps/gofig/render/textlayout"
)

func TestPlanAndPersistNativeTextLayout(t *testing.T) {
	ctx := context.Background()
	doc, err := New(ctx, "Product Poster")
	if err != nil {
		t.Fatal(err)
	}
	const original = "316 不锈钢 · 24H 保温 · 一键开盖"
	id, err := doc.AddLayer(ctx, LayerSpec{
		Parent: doc.Pages()[0], Kind: "TEXT", Name: "主标题",
		Bounds: Bounds{X: 42, Y: 104, Width: 516, Height: 108},
		Text:   original, FontFamily: fontfallback.DefaultFamily(), FontStyle: "Regular", FontSize: 40,
	})
	if err != nil {
		t.Fatal(err)
	}
	fonts, err := fontfallback.NewDefault()
	if err != nil {
		t.Fatal(err)
	}
	opts := textlayout.Constraints{MinFontSize: 32, MaxLines: 2, BalanceLines: true, Policy: textlayout.WrapThenShrink}
	fit, err := doc.PlanText(ctx, id, fonts, opts)
	if err != nil || !fit.Fits || fit.FontSize != 40 || len(fit.Lines) != 2 {
		t.Fatalf("layout fit=%+v, err=%v", fit, err)
	}
	before, ok := doc.Layer(id)
	if !ok || before.Text != original {
		t.Fatalf("PlanText unexpectedly modified document: %+v", before)
	}
	if err = doc.ApplyTextLayout(ctx, id, fit); err != nil {
		t.Fatal(err)
	}
	after, ok := doc.Layer(id)
	if !ok || after.FontSize != 40 || after.Text != strings.Join(fit.Lines, "\n") {
		t.Fatalf("native editable layout not persisted: %+v", after)
	}
	var encoded bytes.Buffer
	if err = doc.Write(ctx, &encoded); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Open(ctx, bytes.NewReader(encoded.Bytes()), int64(encoded.Len()))
	if err != nil {
		t.Fatal(err)
	}
	saved, ok := reloaded.Layer(id)
	if !ok || saved.Text != after.Text || saved.FontSize != after.FontSize {
		t.Fatalf("native document roundtrip changed layout: %+v", saved)
	}
	if err = doc.ApplyTextLayout(ctx, id, fit); err == nil {
		t.Fatal("stale result must not be applied after text changes")
	}
}
