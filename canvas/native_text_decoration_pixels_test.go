//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"encoding/base64"
	"encoding/json/v2"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/godeps/gofig/render"
)

// This run has real descenders that interrupt two dotted spans. The adjacent
// wave retains its own foreground, thickness, offset and continuous coverage.
func TestEditableDecorationsRoundTrip(t *testing.T) {
	font, err := filepath.Abs("../testdata/fonts/InterVariable.ttf")
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := render.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	native := Native{Renderer: renderer, Font: "Inter"}
	const jsx = `<Frame name="Decorations" w={210} h={92} bg="#ffffff">
		<Text name="Advanced" x={4} y={3} w={200} h={70} size={24} font="Inter"
			textAutoResize="none" textDecoration="underline" textDecorationStyle="wavy"
			textDecorationThickness={2} textUnderlineOffset={3} textDecorationColor="#d11240" textDecorationSkipInk={false}><Span
			textDecorationStyle="dotted" textDecorationColor="#208060" textDecorationThickness={4}
			textUnderlineOffset={1} textDecorationSkipInk>gypsy</Span> Wave</Text>
		<Text x={4} y={54} w={200} h={38} size={24} font="Inter" textAutoResize="none"
			textDecoration="underline" textDecorationColor="#d11240"><Span textDecoration="strikethrough"
			textDecorationColor="#208060">Strike</Span> gypqy</Text></Frame>`
	snapshot := func(b Backend, input string) (image.Image, string) {
		t.Helper()
		dir := t.TempDir()
		s, _, err := b.Open(t.Context(), Spec{RunID: "text-decoration", InputPath: input, OutputDir: dir, MaxSteps: 6})
		if err != nil {
			t.Fatalf("%T open: %v", b, err)
		}
		defer s.Close()
		if input == "" {
			args, err := json.Marshal(map[string]string{"jsx": jsx})
			if err != nil {
				t.Fatal(err)
			}
			nativeCall(t, s, Command{Action: "tool", Name: "render", Args: args})
		}
		rep := nativeCall(t, s, Command{Action: "preview"})
		if rep.Image == nil {
			t.Fatal("missing preview")
		}
		data, err := base64.StdEncoding.DecodeString(rep.Image.Base64)
		if err != nil {
			t.Fatal(err)
		}
		pic, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if pic.Bounds() != image.Rect(0, 0, 210, 92) {
			t.Fatalf("unexpected frame %v", pic.Bounds())
		}
		if input != "" {
			return pic, input
		}
		out := nativeCall(t, s, Command{Action: "finalize"}).Output
		if out.Size <= 0 {
			t.Fatal("decoration did not save")
		}
		return pic, filepath.Join(dir, out.Path)
	}
	actual, source := snapshot(native, "")
	var red, green int
	for y := 25; y < 34; y++ {
		for x := 0; x < 150; x++ {
			rr, gg, bb, _ := actual.At(x, y).RGBA()
			r, g, b := int(rr>>8), int(gg>>8), int(bb>>8)
			if r-g > 30 && r-b > 30 {
				red++
				if x < 68 || x > 136 {
					t.Fatal("wave continued through dotted span")
				}
			}
			if g-r > 24 && g-b > 9 {
				green++
				if x < 36 || x > 49 {
					t.Fatal("dotted underline crossed a descender")
				}
			}
		}
	}
	if red < 130 || green < 27 {
		t.Fatalf("missing visible wave or dotted ink (%d, %d)", red, green)
	}
	// These two rows use the font's own metrics (Inter post and OS/2), which
	// differ from this size's optical shaping instance by a whole output pixel.
	var underline, strike int
	for y := 66; y < 85; y++ {
		for x := 0; x < 150; x++ {
			rr, gg, bb, _ := actual.At(x, y).RGBA()
			r, g, b := int(rr>>8), int(gg>>8), int(bb>>8)
			if r-g > 30 && r-b > 30 {
				underline++
				if y < 82 || y > 83 {
					t.Fatalf("font underline at row %d", y)
				}
			}
			if g-r > 24 && g-b > 9 {
				strike++
				if y < 69 || y > 70 {
					t.Fatalf("font strike at row %d", y)
				}
			}
		}
	}
	if underline < 88 || strike < 115 {
		t.Fatalf("missing face metrics (%d, %d)", underline, strike)
	}
	reopened, _ := snapshot(native, source)
	if mean, _ := imageChannelDifference(actual, reopened); mean != 0 {
		t.Fatalf("native decorations changed on reopen (%g)", mean)
	}
	if exe := os.Getenv("GOFIG_TEST_TS_WORKER"); exe != "" {
		ref := Local{Executable: exe}
		want, tsFile := snapshot(ref, "")
		fromNative, _ := snapshot(ref, source)
		fromTS, _ := snapshot(native, tsFile)
		for label, pic := range map[string]image.Image{"authored": actual, "native file in TS": fromNative, "TS file in native": fromTS} {
			// Saved vector glyphs and live SkParagraph differ at antialiased glyph edges.
			// Compare the actual colored decoration masks independently of those black outlines.
			different := 0
			ink := func(im image.Image, x, y int) int {
				rr, gg, bb, _ := im.At(x, y).RGBA()
				r, g, b := int(rr>>8), int(gg>>8), int(bb>>8)
				if r-g > 30 && r-b > 30 {
					return 1
				}
				if g-r > 24 && g-b > 9 {
					return 2
				}
				return 0
			}
			for y := 0; y < want.Bounds().Dy(); y++ {
				for x := 0; x < want.Bounds().Dx(); x++ {
					if ink(pic, x, y) != ink(want, x, y) {
						different++
					}
				}
			}
			mean, _ := imageChannelDifference(pic, want)
			if mean > 1.5 || different > 6 {
				t.Errorf("%s differs from TS: MAE %.4f, decoration mask differs at %d pixels", label, mean, different)
			}

		}
	}
}
