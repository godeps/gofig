package codec

import (
	"strings"
	"testing"
)

func TestStoredListMarkerUsesStartOfItsRealGroup(t *testing.T) {
	plain := map[string]any{"lineType": "PLAIN"}
	item := func(first bool) map[string]any {
		return map[string]any{"lineType": "UNORDERED_LIST", "indentationLevel": int32(1), "isFirstLineOfList": first}
	}
	source := map[string]any{"lines": []any{plain, item(true), item(false)}}
	line := func(first, end uint32, y float32) map[string]any {
		return map[string]any{"firstCharacter": first, "endCharacter": end, "lineHeight": float32(10), "position": map[string]any{"x": float32(0), "y": y}}
	}
	glyph := func(y float32, char *uint32) map[string]any {
		g := map[string]any{"position": map[string]any{"y": y}}
		if char != nil {
			g["firstCharacter"] = *char
		}
		return g
	}
	text := "intro\nA\nB"
	glyphs := []any{glyph(10, new(uint32(0))), glyph(20, nil), glyph(20, new(uint32(6))), glyph(30, nil), glyph(30, new(uint32(8)))}
	metrics := map[string]any{"glyphs": glyphs, "baselines": []any{line(0, 6, 10), line(6, 8, 20), line(8, 9, 30)}}
	m, err := archivedListMarkers(text, source, metrics)
	if err != nil || len(m) != 2 || m[1] != 6 || m[3] != 6 {
		t.Fatalf("saved marker group mapping %v: %v", m, err)
	}
	nested := source["lines"].([]any)[2].(map[string]any)
	nested["indentationLevel"] = int32(2)
	nested["lineType"] = "ORDERED_LIST"
	plain["isFirstLineOfList"] = true
	plain["sourceDirectionality"] = "LTR"
	m, err = archivedListMarkers(text, source, metrics)
	if err != nil || m[3] != 6 {
		t.Fatalf("stored nested list lost parent marker paint: %v, %v", m, err)
	}
	nested["styleId"] = int32(38)
	style := map[string]any{"styleID": uint32(38), "paragraphIndent": float32(0), "paragraphSpacing": float32(0), "listSpacing": float32(0)}
	if _, err := archivedListMarkers(text, source, metrics); err == nil || !strings.Contains(err.Error(), "38") {
		t.Fatalf("缺失段落样式的缓存通过验证: %v", err)
	}
	source["styleOverrideTable"] = []any{style}
	if m, err = archivedListMarkers(text, source, metrics); err != nil || m[3] != 6 || nested["styleId"] != int32(38) {
		t.Fatalf("零段落度量的真实样式无法使用，或原始字段被改写: %v, %v", m, err)
	}
	style["paragraphSpacing"] = float32(8)
	if m, err = archivedListMarkers(text, source, metrics); err != nil || m[3] != 6 {
		t.Fatalf("字形坐标已保存的间距未通过验证: %v, %v", m, err)
	}
	style["paragraphSpacing"] = float32(-8)
	if _, err := archivedListMarkers(text, source, metrics); err == nil || !strings.Contains(err.Error(), "paragraphSpacing") {
		t.Fatalf("无效的段落度量通过验证: %v", err)
	}
	style["paragraphSpacing"] = float32(0)
	metrics["glyphs"] = glyphs[:3]
	if _, err := archivedListMarkers(text, source, metrics); err == nil {
		t.Fatal("missing marker for final paragraph accepted")
	}
	metrics["glyphs"] = glyphs
	glyphs[3] = glyph(20, nil)
	if _, err := archivedListMarkers(text, source, metrics); err == nil {
		t.Fatal("marker inherited across baselines")
	}
}

func TestExplicitPlacedListDefersMarkersButKeepsUnknownFieldsStrict(t *testing.T) {
	data := map[string]any{"characters": "First", "lines": []any{map[string]any{"lineType": "UNORDERED_LIST", "indentationLevel": int32(1), "isFirstLineOfList": true}}}
	if err := CheckPlacedTextData(data); err != nil {
		t.Fatal(err)
	}
	if err := CheckComponentTextData(data); err == nil {
		t.Fatal("live layout cannot synthesize an archived list marker")
	}
	if _, err := archivedListMarkers("First", data, nil); err == nil {
		t.Fatal("missing placed marker glyphs were accepted")
	}
	data["unknown"] = true
	if err := CheckPlacedTextData(data); err == nil {
		t.Fatal("unrecognized field on a placed list was accepted")
	}
}

func TestTruncatedHangingListChecksVisibleArchive(t *testing.T) {
	item := func(first bool) any {
		return map[string]any{"lineType": "UNORDERED_LIST", "indentationLevel": int32(1), "isFirstLineOfList": first}
	}
	source := map[string]any{"lines": []any{item(true), item(false)}}
	glyph := func(y float32, char *uint32) any {
		record := map[string]any{"position": map[string]any{"y": y}}
		if char != nil {
			record["firstCharacter"] = *char
		}
		return record
	}
	for _, tc := range []struct {
		name   string
		end    uint32
		glyphs []any
		want   string
	}{
		{name: "段内省略号", end: 1, glyphs: []any{glyph(9, nil), glyph(9, new(uint32(0))), glyph(9, nil)}},
		{name: "段末无省略号", end: 3, glyphs: []any{glyph(9, nil), glyph(9, new(uint32(0))), glyph(9, new(uint32(1)))}},
		{name: "缺少可见标记", end: 1, glyphs: []any{glyph(9, new(uint32(0))), glyph(9, nil)}, want: "缺少实际保存的标记"},
		{name: "错误的省略号基线", end: 1, glyphs: []any{glyph(9, nil), glyph(9, new(uint32(0))), glyph(10, nil)}, want: "省略号未与末行同线"},
		{name: "包含不可见段落的字形", end: 3, glyphs: []any{glyph(9, nil), glyph(9, new(uint32(0))), glyph(9, new(uint32(4)))}, want: "超出可见范围"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			node := Node{Text: "One\nTwo", HangingList: true, TextFormat: TextFormat{Truncate: true, MaxLines: 1}}
			line := map[string]any{
				"firstCharacter": uint32(0), "endCharacter": tc.end, "lineHeight": float32(10),
				"position": map[string]any{"x": float32(0), "y": float32(9)},
			}
			derived := map[string]any{"glyphs": tc.glyphs, "baselines": []any{line}, "truncationStartIndex": int32(-1)}
			_, err := archivedTruncatedListMarkers(node, source, derived)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("归档验证错误 = %v，期望 %q", err, tc.want)
			}
		})
	}
}
