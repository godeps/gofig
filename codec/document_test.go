package codec

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/godeps/gofig/codec/kiwi"
)

func TestOpenDocumentIndexesPages(t *testing.T) {
	ctx := context.Background()
	for _, name := range []string{"circle-text", "gold-preview", "slots", "variable-override-precedence", "material3"} {
		t.Run(name, func(t *testing.T) {
			document, err := OpenDocument(ctx, openFixture(t, name))
			if err != nil {
				t.Fatal(err)
			}
			root, exists := document.Node(document.Root())
			if !exists || root.Kind != "DOCUMENT" {
				t.Fatalf("文档根无效: %+v", root)
			}
			for _, id := range document.Pages() {
				page, exists := document.Node(id)
				if !exists || page.Kind != "CANVAS" || !page.HasParent || page.Parent != root.ID {
					t.Fatalf("页面身份无效: %+v", page)
				}
			}
		})
	}
}

func TestGoldPreviewEditsLiteralTextWithoutChangingPlainParagraphs(t *testing.T) {
	ctx := t.Context()
	doc, err := OpenDocument(ctx, openFixture(t, "gold-preview"))
	if err != nil {
		t.Fatal(err)
	}
	id := ID{Session: 1, Local: 3476}
	node, found := doc.Node(id)
	if !found || node.Text != "World's largest" {
		t.Fatalf("Gold Preview 的源文字不符: %+v", node)
	}
	lines := func(d *Document) []byte {
		t.Helper()
		data, err := lookupField(ctx, d.node, d.records[d.nodes[id].recordIndex], "textData")
		if err != nil {
			t.Fatal(err)
		}
		value, err := lookupField(ctx, d.node.Field("textData").RecordDefinition(), data, "lines")
		if err != nil || len(value) < 2 {
			t.Fatalf("文字段落未被保留: %v / %v", value, err)
		}
		return value
	}
	paragraph := bytes.Clone(lines(doc))
	if err := doc.SetText(ctx, id, "Gold Preview 本机验收"); err != nil {
		t.Fatal(err)
	}
	var saved bytes.Buffer
	if err := doc.Write(ctx, &saved); err != nil {
		t.Fatal(err)
	}
	archive, err := OpenArchive(bytes.NewReader(saved.Bytes()), int64(saved.Len()))
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenDocument(ctx, archive)
	if err != nil {
		t.Fatal(err)
	}
	if layer, found := reopened.Node(id); !found || layer.Text != "Gold Preview 本机验收" || !bytes.Equal(paragraph, lines(reopened)) {
		t.Fatalf("重开文字没有保留其图层身份和原段落: %+v", layer)
	}
	if err := reopened.SetText(ctx, id, "额外\n段落"); err != nil {
		t.Fatal(err)
	}
	data, _, err := reopened.TextData(ctx, id)
	paragraphs, _ := data["lines"].([]any)
	if err != nil || data["characters"] != "额外\n段落" || len(paragraphs) != 2 {
		t.Fatalf("普通段落重建失败: %v / %v", data, err)
	}
}

func TestNuxtUIPageEditPreservesSourceRecords(t *testing.T) {
	ctx := t.Context()
	source := openFixture(t, "nuxtui")
	doc, err := OpenDocument(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.records) != 315_274 || len(doc.Pages()) == 0 {
		t.Fatalf("Nuxt UI 源记录或页面不完整: %d / %d", len(doc.records), len(doc.Pages()))
	}
	vector, err := doc.VectorNetwork(ctx, ID{Session: 236, Local: 11112})
	if err != nil || vector == nil || len(vector.Vertices) == 0 || len(vector.Segments) == 0 || !vector.HasStrokeStyleReferences() {
		t.Fatalf("Nuxt UI 矢量未保留网络及共享描边样式: %+v / %v", vector, err)
	}
	page := doc.Pages()[0]
	index := doc.nodes[page].recordIndex
	if err := doc.Rename(ctx, page, "Nuxt UI 往返验证"); err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(filepath.Join(t.TempDir(), "nuxt-roundtrip.fig"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if err := doc.Write(ctx, out); err != nil {
		t.Fatal(err)
	}
	info, err := out.Stat()
	if err != nil {
		t.Fatal(err)
	}
	saved, err := OpenArchive(out, info.Size())
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenDocument(ctx, saved)
	if err != nil {
		t.Fatal(err)
	}
	view, found := reopened.Node(page)
	if !found || view.Name != "Nuxt UI 往返验证" || !reflect.DeepEqual(reopened.Pages(), doc.Pages()) || len(reopened.records) != len(doc.records) {
		t.Fatal("Nuxt UI 重开后页面身份、名称或记录数发生变化")
	}
	for i, record := range reopened.records {
		if i != index && !bytes.Equal(record, doc.records[i]) {
			t.Fatalf("修改页面名称时第 %d 条其他记录发生变化", i)
		}
	}
	if len(saved.members) != len(source.members) {
		t.Fatal("写回时归档成员数量发生变化")
	}
	for name, member := range source.members {
		if member == source.canvas {
			continue
		}
		result := saved.members[name]
		if result == nil || result.CRC32 != member.CRC32 || result.CompressedSize64 != member.CompressedSize64 || result.Method != member.Method {
			t.Fatalf("写回时资源 %q 发生变化", name)
		}
	}
}

func TestDocumentReadsTypographyAndStructuredMetadata(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "排版")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	title, err := doc.AddLayer(ctx, LayerSpec{
		Parent: page, Kind: "TEXT", Name: "标题", Text: "排版示例",
		Bounds: Bounds{Width: 300, Height: 100}, FontSize: 20, FontFamily: "Inter", FontStyle: "Regular",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.patchFields(ctx, doc.nodes[title], map[string]any{
		"lineHeight":                 map[string]any{"value": float32(1.5), "units": "RAW"},
		"letterSpacing":              map[string]any{"value": float32(2), "units": "PIXELS"},
		"fontVariantCommonLigatures": false,
		"fontVariantNumericSpacing":  "TABULAR",
		"toggledOnOTFeatures":        []any{"LIGA", "KERN"},
		"toggledOffOTFeatures":       []any{"KERN", "CALT"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := doc.patchFields(ctx, doc.nodes[page], map[string]any{
		"guides": []any{map[string]any{"axis": "Y", "offset": float32(62), "guid": map[string]any{
			"sessionID": uint32(10), "localID": uint32(12),
		}}},
	}); err != nil {
		t.Fatal(err)
	}
	var edited bytes.Buffer
	if err := doc.Write(ctx, &edited); err != nil {
		t.Fatal(err)
	}
	archive, err := OpenArchive(bytes.NewReader(edited.Bytes()), int64(edited.Len()))
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenDocument(ctx, archive)
	if err != nil {
		t.Fatal(err)
	}
	node, _ := reopened.Node(title)
	if node.LineHeight != (TextLength{Value: 150, Unit: "PERCENT"}) || node.LineHeight.Pixels(node.FontSize) != 30 ||
		node.LetterSpacing != (TextLength{Value: 2, Unit: "PIXELS"}) {
		t.Fatalf("文字长度未保留原生含义: %+v", node)
	}
	features := []FontFeature{
		{Tag: "LIGA", Enabled: false}, {Tag: "TNUM", Enabled: true}, {Tag: "KERN", Enabled: true}, {Tag: "CALT", Enabled: false},
	}
	if !reflect.DeepEqual(node.FontFeatures, features) {
		t.Fatalf("OpenType 特性顺序和优先级不符: %+v", node.FontFeatures)
	}
	var guides any
	err = reopened.VisitFields(ctx, page, func(field *kiwi.Field, raw []byte) error {
		if field.Name == "guides" {
			var err error
			guides, err = field.DecodeValue(ctx, raw, 32)
			return err
		}
		return nil
	})
	expected := []any{map[string]any{"axis": "Y", "offset": float32(62), "guid": map[string]any{
		"sessionID": uint32(10), "localID": uint32(12),
	}}}
	if err != nil || !reflect.DeepEqual(guides, expected) {
		t.Fatalf("参考线结构不符: %v / %v", guides, err)
	}
}

func TestRenamePreservesUnchangedRecords(t *testing.T) {
	ctx := context.Background()
	archive := openFixture(t, "variable-override-precedence")
	document, err := OpenDocument(ctx, archive)
	if err != nil {
		t.Fatal(err)
	}
	id := document.Pages()[0]
	before, _ := document.Node(id)
	originalRaw := append([][]byte(nil), document.records...)
	if err := document.Rename(ctx, id, "Go 引擎验证"); err != nil {
		t.Fatal(err)
	}
	var edited bytes.Buffer
	if err := document.Write(ctx, &edited); err != nil {
		t.Fatal(err)
	}
	next, err := OpenArchive(bytes.NewReader(edited.Bytes()), int64(edited.Len()))
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenDocument(ctx, next)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := reopened.Node(id)
	before.Name = "Go 引擎验证"
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("修改了其他图层属性: 预期 %+v，实际 %+v", before, after)
	}
	for i, raw := range reopened.records {
		if i != after.recordIndex && !bytes.Equal(raw, originalRaw[i]) {
			t.Fatalf("未修改的 FIG 记录 %d 字节变化", i)
		}
	}
	if !reflect.DeepEqual(document.blobs, reopened.blobs) {
		t.Fatal("原位编辑修改了原始 FIG 路径数据")
	}
}

func TestReadSavedFIGGeometry(t *testing.T) {
	ctx := t.Context()
	doc, err := OpenDocument(ctx, openFixture(t, "circle-text"))
	if err != nil {
		t.Fatal(err)
	}
	var count, editable int
	for _, id := range doc.Nodes() {
		paths, err := doc.Geometry(ctx, id, false)
		if err != nil {
			t.Fatal(err)
		}
		count += len(paths)
		node, _ := doc.Node(id)
		if node.Kind == "VECTOR" {
			network, err := doc.VectorNetwork(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if network != nil && len(network.Vertices) > 0 && len(network.Segments) > 0 {
				editable++
			}
		}
	}
	if count == 0 || editable == 0 {
		t.Fatal("FIG 样稿未读取到已保存的路径和可编辑网络")
	}
}

func TestReadSavedVariableModes(t *testing.T) {
	ctx := t.Context()
	doc, err := OpenDocument(ctx, openFixture(t, "variable-override-precedence"))
	if err != nil {
		t.Fatal(err)
	}
	resources, err := doc.VariableResources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var collection, variable VariableResource
	for _, resource := range resources {
		switch resource.Kind {
		case "VARIABLE_SET":
			collection = resource
		case "VARIABLE":
			variable = resource
		}
	}
	if len(collection.Modes) == 0 || variable.Collection.GUID == nil || *variable.Collection.GUID != collection.ID {
		t.Fatalf("变量与模式集合关联错误: %v", resources)
	}
	if _, found := variable.Values[collection.Modes[0].ID]; !found {
		t.Fatal("已保存的首个模式缺少变量值")
	}
	page := doc.Pages()[0]
	missingMode := ID{Session: 99, Local: 10}
	missingSet := ID{Session: 99, Local: 11}
	guid := func(id ID) map[string]any { return map[string]any{"sessionID": id.Session, "localID": id.Local} }
	entry := func(set ID) any {
		return map[string]any{"variableSetID": map[string]any{"guid": guid(set)}, "variableModeID": guid(missingMode)}
	}
	if err := doc.patchFields(ctx, doc.nodes[page], map[string]any{"variableModeBySetMap": map[string]any{
		"entries": []any{entry(collection.ID), entry(missingSet)},
	}}); err != nil {
		t.Fatal(err)
	}
	index, err := IndexVariables(resources)
	if err != nil {
		t.Fatal(err)
	}
	modes, err := doc.EffectiveVariableModes(ctx, page, index)
	if err != nil || modes[collection.ID] != missingMode || modes[missingSet] != missingMode {
		t.Fatalf("未附带定义的模式声明丢失: %v / %v", modes, err)
	}
	value, err := index.Value(variable, modes)
	baseline, baseErr := index.Value(variable, nil)
	if err != nil || baseErr != nil || !reflect.DeepEqual(value, baseline) {
		t.Fatalf("变量没有采用已保存的默认值: %v / %v", value, err)
	}
}

func TestNewDocumentWritesEditableLayers(t *testing.T) {
	ctx := context.Background()
	document, err := NewDocument(ctx, "画布")
	if err != nil {
		t.Fatal(err)
	}
	page := document.Pages()[0]
	background, err := document.AddLayer(ctx, LayerSpec{
		Parent: page, Kind: "RECTANGLE", Name: "背景",
		Bounds: Bounds{Width: 680, Height: 480}, Solid: &Color{B: 1, A: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	title, err := document.AddLayer(ctx, LayerSpec{
		Parent: page, Kind: "TEXT", Name: "标题",
		Bounds: Bounds{X: 24, Y: 32, Width: 500, Height: 80}, Solid: &Color{R: 1, G: 1, B: 1, A: 1},
		Text: "从对话开始", FontFamily: "Inter", FontStyle: "Regular", FontSize: 36,
	})
	if err != nil {
		t.Fatal(err)
	}
	var export bytes.Buffer
	if err := document.Write(ctx, &export); err != nil {
		t.Fatal(err)
	}
	archive, err := OpenArchive(bytes.NewReader(export.Bytes()), int64(export.Len()))
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenDocument(ctx, archive)
	if err != nil {
		t.Fatal(err)
	}
	reopenedPage, _ := reopened.Node(page)
	if !reflect.DeepEqual(reopenedPage.Children, []ID{background, title}) {
		t.Fatalf("图层顺序不符: %v", reopenedPage.Children)
	}
	node, found := reopened.Node(title)
	if !found || node.Kind != "TEXT" || node.Text != "从对话开始" || node.FontFamily != "Inter" ||
		node.FontSize != 36 || node.Transform[2] != 24 || node.Transform[5] != 32 {
		t.Fatalf("文字层不符: %+v", node)
	}
}

func TestMaterial3NativeRenameRoundTrip(t *testing.T) {
	ctx := t.Context()
	base := openFixture(t, "material3")
	before := mergeDoc(t, base)
	var selected Node
	for _, id := range before.Nodes() {
		node, _ := before.Node(id)
		if node.Kind == "TEXT" && node.Text != "" {
			selected = node
			break
		}
	}
	if selected.Kind == "" {
		t.Fatal("Material 3 样稿缺少文字图层")
	}
	index := selected.recordIndex
	original := append([][]byte(nil), before.records...)
	if err := before.Rename(ctx, selected.ID, "Peek round-trip title"); err != nil {
		t.Fatal(err)
	}
	var saved bytes.Buffer
	if err := before.Write(ctx, &saved); err != nil {
		t.Fatal(err)
	}
	archive := openMergeBytes(t, saved.Bytes())
	after := mergeDoc(t, archive)
	selected.Name = "Peek round-trip title"
	node, found := after.Node(selected.ID)
	if !found || !reflect.DeepEqual(selected, node) {
		t.Fatal("重新打开后，重命名改变了文字或节点结构")
	}
	if !reflect.DeepEqual(before.Pages(), after.Pages()) ||
		!reflect.DeepEqual(before.blobs, after.blobs) || len(original) != len(after.records) {
		t.Fatal("重新打开后，页面、资源或记录总数发生变化")
	}
	for i, raw := range original {
		if i != index && !bytes.Equal(raw, after.records[i]) {
			t.Fatalf("未编辑的记录 %d 字节改变", i)
		}
	}
	for name, member := range base.members {
		if member != base.canvas {
			assertMergeMemberBytes(t, base, archive, name)
		}
	}
	t.Logf("Go FIG: %d 个页面，%d 条记录，%d 个 Blob，重开节点 %s", len(after.Pages()), len(after.records), len(after.blobs), selected.ID)
}
