package codec

import (
	"bytes"
	"strings"
	"testing"
)

func TestInstanceVectorRadiusRequiresPlacedStrokeGeometry(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "矢量描边")
	if err != nil {
		t.Fatal(err)
	}
	outline := func(y float64) []byte {
		path := pathPoints(nil, 1, VectorPoint{X: 0, Y: y})
		path = pathPoints(path, 2, VectorPoint{X: 20, Y: y})
		path = pathPoints(path, 2, VectorPoint{X: 20, Y: y + 3})
		path = pathPoints(path, 2, VectorPoint{X: 0, Y: y + 3})
		return append(path, 0)
	}
	doc.blobs = [][]byte{outline(-1), outline(2), pathPoints(nil, 1, VectorPoint{})}
	geometry := func(index, style uint32) []any {
		return []any{map[string]any{"commandsBlob": index, "styleID": style, "windingRule": "NONZERO"}}
	}
	page := doc.Pages()[0]
	master := occurrenceTestLayer(t, doc, page, "SYMBOL", 20, 10, 0, 0, nil)
	vector := occurrenceTestLayer(t, doc, master, "VECTOR", 20, 0, 0, 5, map[string]any{
		"cornerRadius": float32(24), "strokeWeight": float32(3), "strokeAlign": "CENTER",
		"strokePaints": []any{solidPaint(Color{R: 1, A: 1})}, "strokeGeometry": geometry(0, 0),
	})
	peer := occurrenceTestLayer(t, doc, master, "VECTOR", 20, 0, 0, 5, nil)
	for _, test := range []struct {
		name        string
		radius      float32
		path        ID
		blob, style uint32
		wantErr     string
	}{
		{"同路径的原稿描边", 2, vector, 1, 0, ""},
		{"仅有主件源轮廓", 2, ID{}, 0, 0, "同路径的原稿描边轮廓"},
		{"同级图层的轮廓", 2, peer, 1, 0, "同路径的原稿描边轮廓"},
		{"未确认的轮廓样式", 2, vector, 1, 99, "同路径的原稿描边轮廓"},
		{"零半径改用中心线", 0, vector, 1, 0, "同路径的原稿描边轮廓"},
		{"仅有移动指令", 2, vector, 2, 0, "轮廓没有面积"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fields := map[string]any{"symbolData": map[string]any{"symbolID": encodeID(master), "symbolOverrides": []any{
				map[string]any{"guidPath": occurrenceTestPath(vector), "cornerRadius": test.radius},
			}}}
			if test.path != (ID{}) {
				fields["derivedSymbolData"] = []any{map[string]any{
					"guidPath": occurrenceTestPath(test.path), "strokeGeometry": geometry(test.blob, test.style),
				}}
			}
			root := occurrenceTestLayer(t, doc, page, "INSTANCE", 20, 10, 0, 0, fields)
			reopened := reopenOccurrenceTest(t, doc)
			reached, drawn := false, false
			err := reopened.WalkInstance(ctx, root, func(occurrence InstanceOccurrence, children func() error) error {
				if occurrence.Layer.ID != vector {
					return children()
				}
				reached = true
				shape, err := reopened.OccurrenceStrokeShape(ctx, occurrence)
				if err != nil {
					return err
				}
				drawn = len(shape.Outlines) == 1 && bytes.Equal(shape.Outlines[0].Commands, doc.blobs[1]) &&
					occurrence.Layer.Radius == 2
				return children()
			})
			if test.wantErr == "" {
				if err != nil || !drawn {
					t.Fatalf("未使用该放置的描边: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), test.wantErr) ||
				drawn || !reached && !strings.Contains(err.Error(), root.String()+"/"+vector.String()) {
				t.Fatalf("应保留原始放置和矢量诊断: %v", err)
			}
		})
	}
}
