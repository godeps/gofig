package codec

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestPlacedLinkDecorationsRoundTrip(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "链接装饰")
	if err != nil {
		t.Fatal(err)
	}
	page, property := doc.Pages()[0], ID{Session: 9, Local: 1}
	const text = "A😀B C"
	link := func(id uint32, url string) map[string]any {
		return map[string]any{"styleID": id, "hyperlink": map[string]any{"url": url}, "textDecoration": "UNDERLINE"}
	}
	const url = "https://example.invalid/reference"
	propertyText := map[string]any{
		"characters": text, "characterStyleIDs": []any{uint32(0), uint32(5), uint32(5), uint32(5), uint32(0), uint32(8)},
		"styleOverrideTable": []any{link(8, url), link(5, url)},
	}
	literal := func(data map[string]any) map[string]any { return map[string]any{"textValue": data} }
	base := map[string]any{"characters": "ABC"}
	master := occurrenceTestLayer(t, doc, page, "SYMBOL", 60, 20, 0, 0, map[string]any{
		"componentPropDefs": []any{map[string]any{"id": encodeID(property), "type": "TEXT", "name": "Label", "initialValue": literal(base)}},
	})
	label := occurrenceTestLayer(t, doc, master, "TEXT", 60, 20, 0, 0, map[string]any{
		"textData": base, "fontSize": float32(14),
		"parameterConsumptionMap": map[string]any{"entries": []any{map[string]any{
			"variableField": "TEXT_DATA", "variableData": map[string]any{
				"dataType": "PROP_REF", "value": map[string]any{"propRefValue": map[string]any{"defId": encodeID(property)}},
			},
		}}},
	})
	point := func(x, y float32) map[string]any { return map[string]any{"x": x, "y": y} }
	glyph := func(char uint32, x float32) map[string]any {
		return map[string]any{"firstCharacter": char, "position": point(x, 14), "fontSize": float32(14)}
	}
	bounds := func(x, y, w, h float32) map[string]any { return map[string]any{"x": x, "y": y, "w": w, "h": h} }
	box := func(id int32, x, w float32) map[string]any {
		return map[string]any{"hyperlinkID": id, "url": url, "bounds": bounds(x, 1, w, 18)}
	}
	metrics := map[string]any{
		"baselines": []any{map[string]any{"firstCharacter": uint32(0), "endCharacter": uint32(6),
			"position": point(0, 14), "lineY": float32(0), "lineHeight": float32(20), "width": float32(54)}},
		"glyphs":         []any{glyph(0, 0), glyph(1, 10), glyph(3, 23), glyph(4, 34), glyph(5, 42)},
		"hyperlinkBoxes": []any{box(2, 42, 12), box(1, 10, 24)},
		"decorations": []any{
			map[string]any{"styleID": uint32(61), "rects": []any{bounds(10, 16, 24, 1)}},
			map[string]any{"styleID": uint32(40), "rects": []any{bounds(42, 16, 12, 1)}},
		},
	}
	root := occurrenceTestLayer(t, doc, page, "INSTANCE", 60, 20, 0, 0, map[string]any{
		"symbolData":               map[string]any{"symbolID": encodeID(master)},
		"componentPropAssignments": []any{map[string]any{"defID": encodeID(property), "value": literal(propertyText)}},
		"derivedSymbolData": []any{
			map[string]any{"guidPath": occurrenceTestPath(label), "derivedTextData": metrics},
		},
	})
	doc = reopenOccurrenceTest(t, doc)
	check := func(withFailures bool) {
		t.Helper()
		err := doc.WalkInstance(ctx, root, func(o InstanceOccurrence, children func() error) error {
			if o.Layer.ID != label {
				return children()
			}
			if o.Layer.Text != text || !reflect.DeepEqual(o.PropertyTextData, propertyText) || len(o.Edits) != 1 ||
				!reflect.DeepEqual(o.Edits[0].TextMetrics, metrics) {
				t.Fatalf("保存的属性文字、样式或链接几何改变: %q / %v", o.Layer.Text, o.Edits)
			}
			ranges, styles, err := NewStyleResolver(doc).NativeTextRuns(ctx, o.Layer, propertyText, metrics, nil)
			if err != nil {
				t.Fatal(err)
			}
			rects, err := StyledTextDecorationRects(metrics)
			if err != nil || len(rects) != 2 {
				t.Fatalf("装饰不符: %v / %v", rects, err)
			}
			resolved, err := PlacedTextDecorationStyles(propertyText, metrics, ranges, styles, rects)
			if err != nil || len(resolved) != 2 || resolved[0].StyleID != 5 || resolved[1].StyleID != 8 ||
				resolved[0].Bounds != rects[0].Bounds || resolved[1].Bounds != rects[1].Bounds ||
				rects[0].StyleID != 61 || rects[1].StyleID != 40 {
				t.Fatalf("未按同一 URL 的不同 UTF-16 区间对齐，或破坏原缓存: %v / %v", resolved, err)
			}
			// An actual saved rule can have gaps around descenders. The target,
			// complete character range, baseline and both outer edges still match.
			left, right := rects[0], rects[0]
			left.Width = 8
			right.X += 12
			right.Width -= 12
			split := []TextDecorationRect{left, right, rects[1]}
			parts, err := PlacedTextDecorationStyles(propertyText, metrics, ranges, styles, split)
			if err != nil || len(parts) != 3 || parts[0].StyleID != 5 || parts[1].StyleID != 5 || parts[0].Bounds != left.Bounds || parts[1].Bounds != right.Bounds {
				t.Fatalf("split saved hyperlink: %v %v", parts, err)
			}
			split[1].Width--
			if _, err := PlacedTextDecorationStyles(propertyText, metrics, ranges, styles, split); err == nil {
				t.Fatal("incomplete split underline accepted")
			}
			// The underline of Public Sans descends below the font's clickable box.
			edge := slices.Clone(rects)
			edge[0].Y, edge[0].Height = 18.8, 1
			if _, err := PlacedTextDecorationStyles(propertyText, metrics, ranges, styles, edge); err != nil {
				t.Fatalf("underline intersecting its link at the bottom of the line: %v", err)
			}
			edge[0].Height = 2
			if _, err := PlacedTextDecorationStyles(propertyText, metrics, ranges, styles, edge); err == nil {
				t.Fatal("underline crossing the line box was accepted")
			}
			if withFailures {
				checkBadPlacedDecorationAliases(t, propertyText, metrics, ranges, styles, rects)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	check(true)
	if err := doc.SetComponentProperty(ctx, root, property, text); err != nil {
		t.Fatal(err)
	}
	if err := doc.SetComponentProperty(ctx, root, property, "A😀C D"); err == nil || !strings.Contains(err.Error(), "新的放置排版") {
		t.Fatalf("同长度新文字复用了旧放置缓存: %v", err)
	}
	x := float32(11)
	if err := doc.SetGeometry(ctx, root, GeometryChange{X: &x}); err != nil {
		t.Fatal(err)
	}
	doc = reopenOccurrenceTest(t, doc)
	node, _ := doc.Node(root)
	if node.Transform[2] != x {
		t.Fatal("实例移动未写回")
	}
	check(false)
}

func checkBadPlacedDecorationAliases(t *testing.T, propertyText, metrics map[string]any, ranges []TextStyleRange,
	styles map[uint32]TextRunStyle, rects []TextDecorationRect) {
	t.Helper()
	for _, test := range []struct {
		name, diagnostic string
		edit             func(map[string]any, []TextDecorationRect)
	}{
		{"区间不匹配", "无法对齐", func(cache map[string]any, rects []TextDecorationRect) {
			boxes := slices.Clone(cache["hyperlinkBoxes"].([]any))
			box := maps.Clone(boxes[1].(map[string]any))
			bounds := maps.Clone(box["bounds"].(map[string]any))
			bounds["w"], rects[0].Width = float32(23), 23
			box["bounds"], boxes[1] = bounds, box
			cache["hyperlinkBoxes"] = boxes
		}},
		{"源编号冲突", "冲突", func(_ map[string]any, rects []TextDecorationRect) { rects[0].StyleID = 8 }},
		{"下划线在基线上方", "无法对齐", func(_ map[string]any, rects []TextDecorationRect) { rects[0].Y = 8 }},
		{"重复缓存编号", "冲突", func(_ map[string]any, rects []TextDecorationRect) { rects[1].StyleID = rects[0].StyleID }},
		{"同位置多个框", "多个链接框", func(cache map[string]any, _ []TextDecorationRect) {
			boxes := slices.Clone(cache["hyperlinkBoxes"].([]any))
			cache["hyperlinkBoxes"] = append(boxes, boxes[1])
		}},
		{"未确认的链接目标", "无法对齐", func(cache map[string]any, _ []TextDecorationRect) {
			boxes := slices.Clone(cache["hyperlinkBoxes"].([]any))
			box := maps.Clone(boxes[1].(map[string]any))
			box["url"], boxes[1] = "https://example.invalid/other", box
			cache["hyperlinkBoxes"] = boxes
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			cache, copiedRects := maps.Clone(metrics), slices.Clone(rects)
			test.edit(cache, copiedRects)
			_, err := PlacedTextDecorationStyles(propertyText, cache, ranges, styles, copiedRects)
			if err == nil || !strings.Contains(err.Error(), test.diagnostic) {
				t.Fatalf("期望 %q 诊断，得到 %v", test.diagnostic, err)
			}
		})
	}
}
