//go:build gofig_native && cgo

package preview

import (
	"bytes"
	"image/png"
	"os"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/render"
)

func TestArchivedEmojiDrawsOneColorImageAboveEveryTextPaint(t *testing.T) {
	path := os.Getenv("GOFIG_TEST_EMOJI_FONT")
	if path == "" {
		t.Skip("set GOFIG_TEST_EMOJI_FONT for the offline Noto Color Emoji face")
	}
	r, err := render.NewRenderer([]string{path})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	ctx := t.Context()
	const fs = float32(12)
	record := map[string]any{"commandsBlob": uint32(0), "fontSize": fs, "firstCharacter": uint32(0), "position": map[string]any{"x": float32(1), "y": float32(11)}, "emojiCodePoints": []any{uint32(0x1f44b)}}
	newDoc := func() *codec.Document {
		return occurrenceTestDocument(t, []any{occurrenceTestRectBlob(0, -.07, 1, .93)}, occurrenceTestLayer(2, 1, "TEXT", 0, 0, 20, 24, map[string]any{"fontSize": fs, "fontName": map[string]any{"family": "DM Sans", "style": "Regular", "postscript": "DMSans-Regular"}, "textData": map[string]any{"characters": "👋"}, "derivedTextData": map[string]any{"glyphs": []any{record}}}))
	}
	doc := newDoc()
	id := codec.ID{Local: 2}
	n, _ := doc.Node(id)
	glyphs, err := doc.SavedTextOutlines(ctx, id)
	if err != nil || len(glyphs) != 1 || glyphs[0].Emoji != "👋" {
		t.Fatalf("archive code points: %v %v", glyphs, err)
	}
	b := frameBuilder{layout: NewLayoutView(doc, r)}
	black := codec.Paint{Kind: "SOLID", Visible: true, Opacity: 1, Color: codec.Color{A: 1}}
	err = b.drawTextOutlines(ctx, n, [6]float32{1, 0, 0, 0, 1, 0}, glyphs, nil, []codec.Paint{black, black})
	if err != nil || len(b.frame.Draws) != 1 || b.frame.Draws[0].Op != render.Image || b.frame.Draws[0].Transform[2] != 1 || b.frame.Draws[0].Height != fs {
		t.Fatalf("single emoji image: %+v %v", b.frame.Draws, err)
	}
	img, err := png.Decode(bytes.NewReader(b.frame.Draws[0].Encoded))
	if err != nil {
		t.Fatal(err)
	}
	colored := 0
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			rr, g, bb, a := img.At(x, y).RGBA()
			if a > 0 && max(rr, g, bb)-min(rr, g, bb) > 1000 {
				colored++
			}
		}
	}
	if img.Bounds().Dx() != 160 || img.Bounds().Dy() != 160 || colored < 100 {
		t.Fatalf("missing independent color image: %v %d", img.Bounds(), colored)
	}
	record["emojiCodePoints"] = []any{uint32(0xd800)}
	if _, err := newDoc().SavedTextOutlines(ctx, id); err == nil {
		t.Fatal("surrogate code point accepted")
	}
}
