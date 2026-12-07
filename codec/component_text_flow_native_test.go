//go:build gofig_native && cgo

package codec

import (
	"bytes"
	"testing"
)

func TestReadOnlyOccurrenceTextFlowUsesOnlyProvenCache(t *testing.T) {
	for _, tc := range []struct {
		name     string
		savedY   float32
		wantY    float32
		locked   bool
		explicit bool
	}{
		{name: "锁定的兄弟仍可投影", savedY: 39, wantY: 203, locked: true},
		{name: "已经重排的缓存", savedY: 203, wantY: 203},
		{name: "无法证明过期的缓存", savedY: 71, wantY: 71},
		{name: "作者显式指定位置", savedY: 39, wantY: 39, explicit: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			doc, err := NewDocument(ctx, "实例流内位置")
			if err != nil {
				t.Fatal(err)
			}
			page := doc.Pages()[0]
			master := occurrenceTestLayer(t, doc, page, "SYMBOL", 260, 260, 0, 0, nil)
			flow := occurrenceTestLayer(t, doc, master, "FRAME", 180, 240, 20, 10, nil)
			if err := doc.SetStackLayout(ctx, flow, StackLayout{Direction: "VERTICAL", PrimarySize: "FIXED", CounterSize: "FIXED", Gap: 5}); err != nil {
				t.Fatal(err)
			}
			label, err := doc.AddLayer(ctx, LayerSpec{
				Parent: flow, Kind: "TEXT", Text: "Before", TextAutoResize: "HEIGHT",
				Bounds: Bounds{Width: 85, Height: 34}, FontFamily: "Inter", FontStyle: "Regular", FontSize: 14,
			})
			if err != nil {
				t.Fatal(err)
			}
			rect, err := doc.AddLayer(ctx, LayerSpec{
				Parent: flow, Kind: "RECTANGLE", Bounds: Bounds{Y: 39, Width: 18, Height: 12},
				Visual: LayerVisual{Locked: tc.locked},
			})
			if err != nil {
				t.Fatal(err)
			}
			other := occurrenceTestLayer(t, doc, master, "RECTANGLE", 18, 12, 230, 39, nil)
			const literal = "Head\nLong item"
			paragraphs := []InlineTextParagraph{{}, {List: "unordered", Level: 1}}
			source, _ := doc.Node(label)
			text, _, err := doc.inlineReplacementData(ctx, source, literal, nil, paragraphs, nil)
			if err != nil {
				t.Fatal(err)
			}
			path := func(id ID) map[string]any { return map[string]any{"guids": []any{encodeID(id)}} }
			size := map[string]any{"x": float32(85), "y": float32(198)}
			transform := encodeMatrix([6]float32{1, 0, 0, 0, 1, tc.savedY})
			overrides := []any{map[string]any{"guidPath": path(label), "size": size, "textData": text}}
			if tc.explicit {
				overrides = append(overrides, map[string]any{"guidPath": path(rect), "transform": transform})
			}
			owner := occurrenceTestLayer(t, doc, page, "INSTANCE", 260, 260, 270, 0, map[string]any{
				"symbolData": map[string]any{"symbolID": encodeID(master), "symbolOverrides": overrides},
				"derivedSymbolData": []any{
					map[string]any{"guidPath": path(label), "size": size},
					map[string]any{"guidPath": path(rect), "transform": transform},
				},
				"derivedSymbolDataLayoutVersion": int32(1),
			})
			sibling := occurrenceTestLayer(t, doc, page, "INSTANCE", 260, 260, 540, 0, map[string]any{
				"symbolData": map[string]any{"symbolID": encodeID(master)},
			})
			doc = reopenOccurrenceTest(t, doc)
			before := bytes.Clone(doc.records[doc.nodes[owner].recordIndex])
			for id, want := range map[ID]float32{owner: tc.wantY, sibling: 39} {
				got := make(map[ID]float32)
				if err := doc.WalkInstance(ctx, id, func(o InstanceOccurrence, children func() error) error {
					got[o.Layer.ID] = o.Layer.Transform[5]
					return children()
				}); err != nil {
					t.Fatal(err)
				}
				if got[rect] != want || got[other] != 39 {
					t.Fatalf("实例 %s 矩形 y=%v，期望 %v，容器外矩形 y=%v", id, got[rect], want, got[other])
				}
			}
			if tc.locked {
				_, err := doc.ReplaceOccurrenceInlineText(ctx, owner.String()+"/"+label.String(),
					func(Node) (string, []InlineTextRun, []InlineTextParagraph) { return literal, nil, paragraphs },
					func(n Node, _ map[string]any) (Node, error) { return n, nil },
				)
				if err == nil {
					t.Fatal("只读投影使锁定的兄弟位置可被写回")
				}
			}
			if doc.edited || !bytes.Equal(before, doc.records[doc.nodes[owner].recordIndex]) {
				t.Fatal("只读投影修改了原始实例记录")
			}
		})
	}
}
