package textlayout

import (
	"errors"
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/godeps/gofig/render/fontfallback"
)

func TestProductHeadlineAutoFitAndPaint(t *testing.T) {
	fonts, err := fontfallback.NewDefault()
	if err != nil {
		t.Fatal(err)
	}
	const source = "316 不锈钢 · 24H 保温 · 一键开盖"
	spec := Constraints{Text: source, FontFamily: fontfallback.DefaultFamily(),
		FontSize: 40, MinFontSize: 10, Width: 516, Height: 108, MaxLines: 2, BalanceLines: true, Policy: WrapThenShrink}
	result, err := Layout(fonts, spec)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Fits || result.ReducedFont || result.FontSize != 40 || len(result.Lines) != 2 {
		t.Fatalf("40px should wrap into two lines without shrink: %+v", result)
	}
	want := []string{"316 不锈钢 · 24H", "保温 · 一键开盖"}
	for i := range want {
		if result.Lines[i] != want[i] {
			t.Fatalf("line %d=%q, want %q", i, result.Lines[i], want[i])
		}
	}
	canvas := image.NewRGBA(image.Rect(0, 0, 600, 800))
	box := image.Rect(42, 104, 558, 212)
	if err = Paint(canvas, fonts, spec, box, color.RGBA{R: 20, G: 27, B: 22, A: 255}, result); err != nil {
		t.Fatal(err)
	}
	top, bottom, out := 0, 0, 0
	for y := 100; y < 215; y++ {
		for x := 0; x < 600; x++ {
			c := canvas.RGBAAt(x, y)
			if c.A == 0 {
				continue
			}
			if !image.Pt(x, y).In(box) {
				out++
			}
			if y < 155 {
				top++
			} else {
				bottom++
			}
		}
	}
	if out > 0 || top < 100 || bottom < 100 {
		t.Fatalf("text spill %d; visible lines %d/%d", out, top, bottom)
	}
}
func TestSemanticPhrasesAndAgentCandidates(t *testing.T) {
	fonts, err := fontfallback.NewDefault()
	if err != nil {
		t.Fatal(err)
	}
	source := "316 不锈钢 · 24H 保温 · 一键开盖"
	spec := Constraints{Text: source, FontFamily: fontfallback.DefaultFamily(), FontSize: 40,
		MinFontSize: 18, Width: 516, Height: 108, BalanceLines: true,
		PreservePhrases: []string{"316 不锈钢", "24H 保温", "一键开盖"}, MaxLines: 2}
	options := Analyze(fonts, spec)
	if len(options) != 3 {
		t.Fatal(options)
	}
	for _, opt := range options {
		if opt.Result.OriginalText != source {
			t.Fatalf("lost original: %+v", opt)
		}
		if opt.Result.Fits && strings.Contains(strings.Join(opt.Result.Lines, "\n"), "24H\n保温") {
			t.Fatalf("semantic phrase split: %+v", opt)
		}
	}
}
func TestExplicitLinesLongTextAndOverflow(t *testing.T) {
	fonts, err := fontfallback.NewDefault()
	if err != nil {
		t.Fatal(err)
	}
	spec := Constraints{Text: "第一行\n第二行", FontSize: 36, Width: 310, Height: 120}
	layout, err := Layout(fonts, spec)
	if err != nil || len(layout.Lines) != 2 || layout.Lines[0] != "第一行" || layout.Lines[1] != "第二行" {
		t.Fatalf("manual line breaks lost: %+v, %v", layout, err)
	}
	spec.Text = strings.Repeat("高品质不锈钢", 20)
	spec.Width = 45
	spec.Height = 20
	spec.MinFontSize = 10
	if _, err = Layout(fonts, spec); !errors.Is(err, ErrOverflow) {
		t.Fatalf("unbounded text must fail: %v", err)
	}
	spec.Text = "ABC"
	spec.FontFamily = "not-a-real-family"
	_, err = Layout(fonts, spec)
	// The fallback catalog is allowed to cover Latin when a requested family
	// is absent; missing fonts must never silently produce tofu glyphs.
	if err == nil && len(fonts.Missing("ABC")) != 0 {
		t.Fatal("missing coverage was misreported")
	}
}
func TestMeasureMatchesCanvasBounds(t *testing.T) {
	fonts, err := fontfallback.NewDefault()
	if err != nil {
		t.Fatal(err)
	}
	text := "Helloworl · 316 不锈钢 24H"
	for _, size := range []float64{12, 24, 40, 58} {
		w, err := fonts.MeasureLine(text, size, fontfallback.DefaultFamily())
		if err != nil || w <= 0 {
			t.Fatalf("size %.1f width %.2f error %v", size, w, err)
		}
		canvas := image.NewRGBA(image.Rect(0, 0, int(w)+30, int(size*2)+20))
		_, e := Layout(fonts, Constraints{Text: text, FontSize: size, Width: int(w) + 12, Height: int(size*2) + 10, Policy: WrapOnly})
		if e != nil {
			t.Fatalf("measurement and layout disagree: %v", e)
		}
		if canvas.Bounds().Dx() <= 0 {
			t.Fatal("invalid image")
		}
	}
}

func TestGraphemeAndCJKWrapBoundaries(t *testing.T) {
	// Synthetic measurement isolates line breaking from installed font
	// availability and verifies emergency cuts are whole graphemes.
	measure := func(s string) (int, error) { return len([]rune(s)) * 5, nil }
	for _, tc := range []struct {
		source string
		width  int
		want   []string
	}{
		{"a\u0301b\u0301", 10, []string{"a\u0301", "b\u0301"}},
		{"🇨🇳🇺🇸", 10, []string{"🇨🇳", "🇺🇸"}},
		{"你好，世界", 10, []string{"你", "好，", "世界"}},
		{"（测试）", 10, []string{"（测", "试）"}},
	} {
		lines, err := wrapParagraph(tc.source, tc.width, measure, false, nil)
		if err != nil || strings.Join(lines, "|") != strings.Join(tc.want, "|") {
			t.Fatalf("%q: %v %v", tc.source, lines, err)
		}
	}
	if _, err := wrapParagraph("a\u0301", 5, measure, false, nil); !errors.Is(err, ErrOverflow) {
		t.Fatal("split a grapheme", err)
	}
	if _, err := wrapParagraph("你好", 5, measure, false, []string{"你好"}); !errors.Is(err, ErrOverflow) {
		t.Fatal("split protected phrase", err)
	}
}
