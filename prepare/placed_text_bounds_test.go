package prepare

import (
	"reflect"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestNuxtReboundTextKeepsPlacedBoxWithoutPreviousCharactersGlyphs(t *testing.T) {
	doc := openSceneFixture(t, "nuxtui.fig")
	scene := projectFixtureOccurrences(t, doc, figcodec.ID{Session: 3724, Local: 10161})
	want := map[string]float64{
		"Templates":                     24,
		"1700+ components and variants": 24,
		"Two powerful kits":             24,
		"Start quickly with our templates for Landing, Docs, Pricing, Blog, and other essential pages.": 60,
	}
	seen := map[string]bool{}
	validCache := false
	for _, layer := range scene.nodes {
		text, ok := layer["text"].(string)
		if !ok {
			continue
		}
		if text == "Choose between 17K+ components and variants" {
			glyphs := reflect.ValueOf(layer["derivedTextGlyphs"])
			if glyphs.IsValid() && glyphs.Len() == 43 && layer["derivedTextHeight"] != nil {
				validCache = true
			}
		}
		height, ok := want[text]
		if !ok {
			continue
		}
		box, _ := layer["derivedLayout"].(map[string]any)
		if box["width"] != float64(358) || box["height"] != height {
			t.Errorf("placed %q box is %v, expected 358 × %v", text, box, height)
		}
		glyphs := reflect.ValueOf(layer["derivedTextGlyphs"])
		if layer["derivedTextHeight"] != nil || glyphs.IsValid() && glyphs.Len() != 0 {
			t.Errorf("%q reused text metrics or glyphs belonging to a different string", text)
		}
		seen[text] = true
	}
	if !validCache {
		t.Fatal("the matching layout cache of the sibling text was discarded")
	}
	if len(seen) != len(want) {
		t.Fatalf("missing real placed labels: %v", seen)
	}
}

func TestTextBoundsOnlyRestoreOnAnExplicitPlacement(t *testing.T) {
	layer := map[string]any{"type": "TEXT", "derivedLayout": map[string]any{"width": 40, "height": 20}}
	clearPreparedTextMetrics(layer)
	refreshInstanceLayoutHint(layer, nil)
	if layer["derivedLayout"] != nil {
		t.Fatal("a source text layout alone cannot survive rebinding")
	}
	saved := placedTextBox([2]float32{35, 16}, 1.25)
	refreshInstanceLayoutHint(layer, saved)
	if !reflect.DeepEqual(layer["derivedLayout"], map[string]any{"width": 43.75, "height": 20.0}) {
		t.Fatal(layer)
	}
}
