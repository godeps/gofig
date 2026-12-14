package fontfallback

import (
	"errors"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/math/fixed"
)

func TestMixedChineseLatinNumbersWithCoverage(t *testing.T) {
	catalog, err := NewDefault()
	if err != nil {
		t.Fatal(err)
	}
	if missing := catalog.Missing("精确对话稿5def94 · ORIENTAL STUDIO 2026"); len(missing) != 0 {
		t.Fatalf("missing glyphs: %q", string(missing))
	}
	image := image.NewRGBA(image.Rect(0, 0, 950, 160))
	if err := catalog.DrawLine(image, "精确对话稿5def94 ORIENTAL STUDIO 2026", fixed.P(8, 100), 61, color.Black, ""); err != nil {
		t.Fatal(err)
	}
	pixels := 0
	for y := 10; y < 150; y++ {
		for x := 260; x < 930; x++ {
			c := image.RGBAAt(x, y)
			if c.A != 0 {
				pixels++
			}
		}
	}
	if pixels < 300 {
		t.Fatalf("English/numeric suffix lost; painted pixels=%d", pixels)
	}
}

func TestMissingGlyphIsErrorNotSilentTofu(t *testing.T) {
	ttf := filepath.Join(t.TempDir(), "Go-Regular.ttf")
	if err := os.WriteFile(ttf, goregular.TTF, 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Open(ttf)
	if err != nil {
		t.Fatal(err)
	}
	glyph := "稿"
	if missing := c.Missing(glyph); string(missing) != glyph {
		t.Fatalf("expected missing glyph: %q", string(missing))
	}
	img := image.NewRGBA(image.Rect(0, 0, 256, 80))
	err = c.DrawLine(img, "hello 稿", fixed.P(0, 55), 35, color.Black, "")
	if !errors.Is(err, ErrMissingGlyph) {
		t.Fatalf("expected explicit error, got %v", err)
	}
}

func TestOpenCollectionSingleFontAndPreferredFace(t *testing.T) {
	file := filepath.Join(t.TempDir(), "Inter.ttc")
	if err := os.WriteFile(file, goregular.TTF, 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Faces(); len(got) != 1 || got[0].Index != 0 {
		t.Fatalf("collection face: %+v", got)
	}
	img := image.NewRGBA(image.Rect(0, 0, 120, 70))
	if err := c.DrawLine(img, "ABC123", fixed.P(0, 50), 24, color.Black, "Go"); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverRespectsRootsPriorityAndFilters(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"DejaVuSans-Bold.ttf", "DejaVuSans.ttf", "NotoSansSC-Regular.otf", "Untrusted.ttf", "Foo.woff2"} {
		if err := os.WriteFile(filepath.Join(root, name), goregular.TTF, 0600); err != nil {
			t.Fatal(err)
		}
	}
	p := Discover(root)
	if len(p) != 3 || !strings.Contains(p[0], "NotoSansSC-Regular") || !strings.HasSuffix(p[1], "DejaVuSans.ttf") {
		t.Fatalf("unexpected priority: %v", p)
	}
}

func TestRejectInvalidFilesAndDrawingInputs(t *testing.T) {
	if _, err := Open("/no/known/font.ttf"); err == nil {
		t.Fatal("missing explicit font accepted")
	}
	if _, err := Open("relative.ttf"); err == nil {
		t.Fatal("relative font accepted")
	}
	c, e := NewDefault()
	if e != nil {
		t.Fatal(e)
	}
	img := image.NewRGBA(image.Rect(0, 0, 90, 40))
	for _, size := range []float64{math.NaN(), 3, 513} {
		if e := c.DrawLine(img, "test", fixed.P(0, 20), size, color.Black, ""); e == nil {
			t.Fatalf("invalid size %v", size)
		}
	}
	if err := c.DrawLine(img, "hello\nworld", fixed.P(0, 20), 12, color.Black, ""); err == nil {
		t.Fatal("multiple lines allowed")
	}
}

func TestPreferInstalledTypefaceAndFallbackForMissingScript(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Go-Regular.otf")
	if err := os.WriteFile(path, goregular.TTF, 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if !familyMatches("Go Variable", "Go") {
		t.Fatal("variable alias broken")
	}
	if got := c.choose([]rune("ABC"), "Go"); got != 0 {
		t.Fatalf("preferred face index %d", got)
	}
	if got := c.choose([]rune("稿"), "Go"); got != -1 {
		t.Fatalf("missing CJK must not falsely match: %d", got)
	}
}

func TestCatalogConcurrency(t *testing.T) {
	c, err := NewDefault()
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			img := image.NewRGBA(image.Rect(0, 0, 640, 140))
			errs <- c.DrawLine(img, "中文 987 XYZ", fixed.P(3, 95), 42, color.Black, "Inter")
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestOversizeFontRejectedBeforeReading(t *testing.T) {
	p := filepath.Join(t.TempDir(), "huge-noto.ttf")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxFontBytes + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := Open(p); err == nil {
		t.Fatal("oversize font accepted")
	}
}

func TestExtendedGraphemeSegmentation(t *testing.T) {
	for _, source := range []string{"a\u0301", "🇨🇳", "👩‍💻", "👍🏽"} {
		got := clusters(source)
		if len(got) != 1 || string(got[0]) != source {
			t.Fatalf("split extended grapheme %q: %v", source, got)
		}
	}
}
