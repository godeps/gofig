package canvas

import (
	"reflect"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
)

func TestCanvasRenderLayerTypographyFIGRoundTrip(t *testing.T) {
	t.Parallel()
	s := inlineTestSession(t)
	ids := renderDesignTest(t, s, `<>
		<Text name="Rich" w={300} h={50} textAutoResize="none" fontOpticalSizing="none"
			fontVariations={{wght:625,opsz:17}} lang="tr" textDecoration="underline" textDecorationStyle="wavy"
			textDecorationColor="#CC0044" textDecorationThickness={2} textUnderlineOffset={3} textDecorationSkipInk={false}>
			<Span lang="de" textDecorationStyle="dotted" textDecorationColor="#228866" textDecorationThickness={4}
				textUnderlineOffset={5} textDecorationSkipInk fontVariations={{wght:500}}>A😀</Span>B<Span
				textDecorationStyle="solid" textDecorationColor="currentColor" textDecorationThickness="auto"
				textUnderlineOffset="auto">C</Span>
		</Text>
		<Text name="List" hangingList><Paragraph list="unordered">First</Paragraph><Paragraph list="ordered">Second</Paragraph></Text>
		<Text name="Defaults" lang="tr" fontVariations={{opsz:18}} textDecorationStyle="solid"
			textDecorationColor="currentColor" textDecorationThickness="auto" textUnderlineOffset="auto"
			textDecorationSkipInk hangingList={false}>Default</Text>
		<Text name="Language" lang={null}><Span lang="de">ABC</Span></Text>
	</>`)
	doc := reopenInlineTest(t, s.doc)
	if len(ids) != 4 {
		t.Fatalf("新建图层 = %v", ids)
	}
	layer := reopenedDesignFields(t, doc, ids[0])
	checkTextDetails(t, layer, map[string]any{
		"textDecoration": "UNDERLINE", "textDecorationStyle": "WAVY",
		"textDecorationSkipInk": false, "detachOpticalSizeFromFontSize": true,
		"textDecorationThickness": designTestPixels(2), "textUnderlineOffset": designTestPixels(3),
		"fontVariations":           []any{designTestAxis("opsz", 0x6f70737a, 17), designTestAxis("wght", 0x77676874, 625)},
		"textDecorationFillPaints": designTestDecorationColor(.8, 0, float32(68)/255),
	})
	source, _, err := doc.TextData(t.Context(), ids[0])
	if err != nil || source["characters"] != "A😀BC" {
		t.Fatalf("重开后的原始文本 = %v / %v", source, err)
	}
	ranges := figcodec.TextStyleRanges("A😀BC", source)
	wantRanges := []figcodec.TextStyleRange{{Start: 0, End: 3, StyleID: 1}, {Start: 3, End: 4}, {Start: 4, End: 5, StyleID: 2}}
	if !reflect.DeepEqual(ranges, wantRanges) {
		t.Fatalf("重开的 UTF-16 样式范围 = %v，期望 %v", ranges, wantRanges)
	}
	table := figcodec.TextStyleTable(source)
	checkTextDetails(t, table[1], map[string]any{
		"textDecorationStyle": "DOTTED", "textDecorationSkipInk": true,
		"textDecorationThickness": designTestPixels(4), "textUnderlineOffset": designTestPixels(5),
		"fontVariations":           []any{designTestAxis("wght", 0x77676874, 500)},
		"textDecorationFillPaints": designTestDecorationColor(float32(34)/255, float32(136)/255, .4),
	})
	auto := map[string]any{"units": "RAW", "value": float32(0)}
	checkTextDetails(t, table[2], map[string]any{
		"textDecorationStyle": "SOLID", "textDecorationFillPaints": []any{},
		"textDecorationThickness": auto, "textUnderlineOffset": auto,
	})
	list := reopenedDesignFields(t, doc, ids[1])
	checkTextDetails(t, list, map[string]any{"hangingList": true})
	source, _, err = doc.TextData(t.Context(), ids[1])
	if err != nil || source["characters"] != "First\nSecond" {
		t.Fatalf("重开后的原始列表 = %v / %v", source, err)
	}
	lines, _ := source["lines"].([]any)
	if len(lines) != 2 || lines[0].(map[string]any)["lineType"] != "UNORDERED_LIST" ||
		lines[1].(map[string]any)["lineType"] != "ORDERED_LIST" {
		t.Fatalf("重开后的原始列表行 = %v", lines)
	}
	defaults := reopenedDesignFields(t, doc, ids[2])
	checkTextDetails(t, defaults, map[string]any{
		"textDecorationSkipInk": true, "fontVariations": []any{designTestAxis("opsz", 0x6f70737a, 18)},
		"textDecorationStyle": nil, "textDecorationFillPaints": nil, "textDecorationThickness": nil,
		"textUnderlineOffset": nil, "hangingList": nil, "detachOpticalSizeFromFontSize": nil,
	})
	language := reopenedDesignFields(t, doc, ids[3])
	for _, fields := range []map[string]any{layer, table[1], language} {
		checkTextDetails(t, fields, map[string]any{"lang": nil, "textLanguage": nil})
	}
	source, _, err = doc.TextData(t.Context(), ids[3])
	if err != nil || source["characters"] != "ABC" || len(figcodec.TextStyleTable(source)) != 0 {
		t.Fatalf("仅用于排版的语言生成了持久化样式: %v / %v", source, err)
	}
}

func reopenedDesignFields(t *testing.T, doc *figcodec.Document, id figcodec.ID) map[string]any {
	t.Helper()
	fields := make(map[string]any)
	err := doc.VisitFields(t.Context(), id, func(field *kiwi.Field, raw []byte) error {
		value, err := field.DecodeValue(t.Context(), raw, 1<<20)
		fields[field.Name] = value
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return fields
}

func checkTextDetails(t *testing.T, fields, want map[string]any) {
	t.Helper()
	for field, value := range want {
		if got := fields[field]; !reflect.DeepEqual(got, value) {
			t.Errorf("%s = %#v，期望 %#v", field, got, value)
		}
	}
}

func designTestPixels(value float32) map[string]any {
	return map[string]any{"units": "PIXELS", "value": value}
}

func designTestAxis(name string, tag uint32, value float32) map[string]any {
	return map[string]any{"axisName": name, "axisTag": tag, "value": value}
}

func designTestDecorationColor(r, g, b float32) []any {
	return []any{map[string]any{"type": "SOLID", "visible": true, "opacity": float32(1),
		"color": map[string]any{"r": r, "g": g, "b": b, "a": float32(1)}}}
}
