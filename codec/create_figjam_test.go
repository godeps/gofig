package codec_test

import (
	"bytes"
	"encoding/base64"
	"maps"
	"os"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
	"github.com/godeps/gofig/prepare"
	"github.com/godeps/gofig/preview"
)

func TestFigJamSaveReopenPreservesNativeRecords(t *testing.T) {
	ctx := t.Context()
	// 上游测试夹具是 FigJam 导出的剪贴板，包含三种原生节点和连接线的衍生几何。
	html, err := os.ReadFile("../testdata/fixtures/clipboard/figjam-connectors.html")
	if err != nil {
		t.Fatal(err)
	}
	_, payload, found := bytes.Cut(html, []byte("(figma)"))
	if !found {
		t.Fatal("剪贴板缺少画布起始标记")
	}
	payload, _, found = bytes.Cut(payload, []byte("(/figma)"))
	if !found {
		t.Fatal("剪贴板缺少画布结束标记")
	}
	data, err := base64.StdEncoding.DecodeString(string(payload))
	if err != nil {
		t.Fatal(err)
	}
	source := reopenFigJamArchive(t, data)

	tests := []struct {
		localID uint32
		name    string
		kind    string
		fields  []string
	}{
		{
			localID: 71, name: "c-A", kind: "STICKY",
		},
		{
			localID: 79, name: "c-shape", kind: "SHAPE_WITH_TEXT",
			fields: []string{"shapeWithTextType"},
		},
		{
			localID: 86, name: "c-straight-magnets", kind: "CONNECTOR",
			fields: []string{"connectorStart", "connectorEnd", "connectorLineStyle"},
		},
		{
			localID: 90, name: "c-curved-free", kind: "CONNECTOR",
			fields: []string{"connectorStart", "connectorEnd", "connectorLineStyle"},
		},
	}
	originalFields := make(map[codec.ID]map[string][]byte, len(tests))
	for _, test := range tests {
		id := codec.ID{Session: 2, Local: test.localID}
		node, found := source.Node(id)
		if !found || node.Name != test.name || node.Kind != test.kind {
			t.Fatalf("夹具缺少原生 %s 节点 %s", test.kind, id)
		}
		originalFields[id] = figJamRecordFields(t, source, id)
		if err := source.Rename(ctx, id, test.name+" saved"); err != nil {
			t.Fatal(err)
		}
	}
	var saved bytes.Buffer
	if err := source.Write(ctx, &saved); err != nil {
		t.Fatal(err)
	}
	reopened := reopenFigJamArchive(t, saved.Bytes())
	format, version, schema := source.CanvasFormat()
	gotFormat, gotVersion, gotSchema := reopened.CanvasFormat()
	if gotFormat != format || gotVersion != version || !bytes.Equal(gotSchema, schema) {
		t.Fatal("写回改变了原画布头或 schema")
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			id := codec.ID{Session: 2, Local: test.localID}
			node, found := reopened.Node(id)
			if !found || node.Kind != test.kind || node.Name != test.name+" saved" || len(node.Children) != 0 {
				t.Fatalf("重开后的原生节点不符: %+v", node)
			}
			want, got := originalFields[id], figJamRecordFields(t, reopened, id)
			for _, field := range append([]string{"nodeGenerationData", "derivedImmutableFrameData"}, test.fields...) {
				if len(want[field]) == 0 {
					t.Errorf("夹具缺少 %s", field)
				}
			}
			if !maps.EqualFunc(got, want, bytes.Equal) {
				t.Error("保存重开改变了源字段的编码")
			}
			if err := prepare.CheckCompatibilityFor(t.Context(), reopened, id); err != nil {
				t.Errorf("重开的原生 %s 无法生成审阅场景: %v", node.Kind, err)
			}
			width, height := int(node.Width)+40, int(node.Height)+40
			viewport := preview.Viewport{Bounds: codec.Bounds{X: node.Transform[2] - 20, Y: node.Transform[5] - 20, Width: float32(width), Height: float32(height)}, Width: width, Height: height}
			frame, err := preview.Frame(t.Context(), reopened, id, viewport)
			if err != nil || len(frame.Draws) == 0 {
				t.Errorf("重开的 %s 缺少可绘制几何: %v", node.Kind, err)
			}
		})
	}
}

func reopenFigJamArchive(t *testing.T, data []byte) *codec.Document {
	t.Helper()
	archive, err := codec.OpenArchive(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := codec.OpenDocument(t.Context(), archive)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func figJamRecordFields(t *testing.T, doc *codec.Document, id codec.ID) map[string][]byte {
	t.Helper()
	fields := make(map[string][]byte)
	if err := doc.VisitFields(t.Context(), id, func(field *kiwi.Field, encoded []byte) error {
		if field.Name != "name" {
			fields[field.Name] = bytes.Clone(encoded)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return fields
}
