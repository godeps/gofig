package prepare

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/godeps/gofig/bundle"
	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
)

func TestImportedNodeIDsFollowLazyPageAndComponentOrder(t *testing.T) {
	ctx := t.Context()
	id := func(session, local uint32) figcodec.ID { return figcodec.ID{Session: session, Local: local} }
	guid := func(id figcodec.ID) map[string]any {
		return map[string]any{"sessionID": id.Session, "localID": id.Local}
	}
	node := func(id, parent figcodec.ID, position, kind string) map[string]any {
		row := map[string]any{"guid": guid(id), "type": kind, "phase": "CREATED", "name": id.String()}
		if kind != "DOCUMENT" {
			row["parentIndex"] = map[string]any{"guid": guid(parent), "position": position}
		}
		return row
	}
	instance := func(id, parent, definition figcodec.ID, position string) map[string]any {
		row := node(id, parent, position, "INSTANCE")
		row["symbolData"] = map[string]any{"symbolID": guid(definition)}
		return row
	}
	root, page, library := id(0, 0), id(0, 1), id(0, 2)
	group, groupX, groupY := id(1, 10), id(1, 11), id(1, 12)
	x, xLeaf, y, yLeaf := id(1, 20), id(1, 21), id(1, 22), id(1, 23)
	leaf, shape, frame, view, viewLeaf := id(1, 30), id(1, 31), id(1, 40), id(1, 50), id(1, 51)
	libraryLeaf := id(1, 52)
	modes := node(id(0, 8), library, "m", "VARIABLE_SET")
	modes["variableSetModes"] = []any{map[string]any{"id": guid(id(0, 5)), "name": "Default"}}
	rows := []any{
		instance(view, page, group, "b"), instance(groupY, group, y, "b"),
		node(library, root, "z", "CANVAS"), instance(yLeaf, y, leaf, "a"),
		node(root, root, "", "DOCUMENT"), instance(viewLeaf, frame, leaf, "a"),
		node(id(0, 7), library, "j", "RECTANGLE"), node(y, library, "e", "SYMBOL"), modes,
		instance(libraryLeaf, library, leaf, "0"),
		node(page, root, "a", "CANVAS"), node(group, library, "a", "SYMBOL"),
		instance(groupX, group, x, "a"), node(leaf, library, "c", "SYMBOL"),
		node(shape, leaf, "a", "RECTANGLE"), instance(xLeaf, x, leaf, "a"),
		node(x, library, "d", "SYMBOL"), node(frame, page, "a", "FRAME"),
	}
	doc := documentWithIdentityRecords(t, rows)
	slices.Reverse(rows)
	reversed := documentWithIdentityRecords(t, rows)
	first, err := project(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	second, err := project(ctx, reversed)
	if err != nil {
		t.Fatal(err)
	}
	// 验证公开 ID 对应的实际父级、按顺序保存的子级及源组件图层。
	check := func(scene *sceneProjection, parent, occurrence, source figcodec.ID, children ...string) {
		t.Helper()
		layer := scene.nodes[occurrence]
		links, _ := layer["childIds"].([]string)
		if layer["parentId"] != parent.String() || layer["componentId"] != source.String() ||
			!slices.Equal(links, children) || layer["id"] != occurrence.String() {
			t.Fatalf("公开图层 %s: 父级=%v 子级=%v 来源=%v", occurrence, layer["parentId"], links, layer["componentId"])
		}
	}
	for _, scene := range []*sceneProjection{first, second} {
		check(scene, xLeaf, id(0, 4), shape)
		check(scene, yLeaf, id(0, 6), shape)
		check(scene, groupX, id(0, 9), leaf, "0:10")
		check(scene, groupY, id(0, 11), leaf, "0:12")
		check(scene, viewLeaf, id(0, 13), shape)
		check(scene, view, id(0, 14), x, "0:15")
		check(scene, id(0, 14), id(0, 15), leaf, "0:16")
		check(scene, id(0, 15), id(0, 16), shape)
		check(scene, view, id(0, 17), y, "0:18")
		check(scene, libraryLeaf, id(0, 20), shape)
		layer := scene.nodes[id(0, 7)]
		if source := layer["source"].(sourceRecord); source.ID != "0:7" || layer["id"] != "0:7" || layer["parentId"] != "0:2" {
			t.Fatalf("后加载页的源 GUID 改变: %v", layer)
		}
		claims := scene.nodes[view]["instanceOverrides"].(map[string]any)["descendants"].(map[string]any)["entries"].([]preparedEntry)
		if !slices.ContainsFunc(claims, func(claim preparedEntry) bool {
			return claim[0] == "0:14" && slices.ContainsFunc(claim[1].(map[string]any)["entries"].([]preparedEntry), func(field preparedEntry) bool {
				return field[0] == "sourceComponentId" && field[1] == groupX.String()
			})
		}) {
			t.Fatal("嵌套实例的覆盖未保留源图层引用")
		}
	}

	for _, tc := range []struct {
		name   string
		large  bool
		schema string
	}{{"ordinary", false, bundle.Schema}, {"large", true, bundle.LargeSchema}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			stage, err := startProjectionStage(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := stage.close(); err != nil {
					t.Error(err)
				}
			})
			staged, err := projectScene(ctx, reversed, stage, false, tc.large)
			if err != nil {
				t.Fatal(err)
			}
			if _, found := staged.staged[id(0, 19)]; !found {
				t.Fatal("展开的页面实例没有暂存")
			}
			source := bundle.Source{SHA256: bundle.Digest([]byte("imported-identity")), Size: 1}
			inMemory := *first
			inMemory.large = tc.large
			expected, err := writePrepared(ctx, t.TempDir(), source, &inMemory)
			if err != nil {
				t.Fatal(err)
			}
			actual, err := writePrepared(ctx, t.TempDir(), source, staged)
			if err != nil {
				t.Fatal(err)
			}
			if actual.Schema != tc.schema || !reflect.DeepEqual(actual, expected) {
				t.Fatal("记录顺序或暂存改变了准备包")
			}
		})
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := project(canceled, doc); !errors.Is(err, context.Canceled) {
		t.Fatalf("已取消的导入返回 %v", err)
	}
}

func TestImportedNodeIDsReserveDocumentAndLoadModesAfterPlaceholder(t *testing.T) {
	scene := &sceneProjection{
		rootView: "0:3",
		values: &preparedVariables{collections: []preparedEntry{
			{"0:8", map[string]any{"modes": []map[string]string{{"modeId": "0:4"}, {"modeId": "0:6"}}}},
		}},
	}
	ids := newImportedNodeIDs(scene, []figcodec.ID{{Local: 1}, {Local: 2}, {Local: 8}, {Session: 1, Local: 5}})
	// 已保存的根占 0:3，临时页占 0:4。随后才加载占用 0:4、0:6 的变量模式。
	for _, want := range []string{"0:5", "0:7", "0:9"} {
		if got := ids.mint().String(); got != want {
			t.Fatalf("分配的 ID 为 %s，期望 %s", got, want)
		}
	}
}

func documentWithIdentityRecords(t *testing.T, records []any, blobs ...any) *figcodec.Document {
	t.Helper()
	ctx := t.Context()
	template, err := figcodec.NewDocument(ctx, "模板")
	if err != nil {
		t.Fatal(err)
	}
	load := func(data *bytes.Buffer) *figcodec.Archive {
		t.Helper()
		input := bytes.NewReader(data.Bytes())
		archive, err := figcodec.OpenArchive(input, input.Size())
		if err != nil {
			t.Fatal(err)
		}
		return archive
	}
	var original bytes.Buffer
	if err := template.Write(ctx, &original); err != nil {
		t.Fatal(err)
	}
	archive := load(&original)
	canvas, err := archive.ReadCanvas(ctx)
	if err != nil {
		t.Fatal(err)
	}
	schema, err := kiwi.DecodeSchema(ctx, canvas.Schema)
	if err != nil {
		t.Fatal(err)
	}
	message, err := schema.Message("Message")
	if err != nil {
		t.Fatal(err)
	}
	canvas.Data, err = message.Build(ctx, map[string]any{
		"type": "NODE_CHANGES", "sessionID": uint32(0), "ackID": uint32(0),
		"nodeChanges": records, "blobs": blobs,
	})
	if err != nil {
		t.Fatal(err)
	}
	var reordered bytes.Buffer
	if err := archive.WriteCanvas(ctx, &reordered, canvas); err != nil {
		t.Fatal(err)
	}
	doc, err := figcodec.OpenDocument(ctx, load(&reordered))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}
