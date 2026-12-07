package prepare

import (
	"reflect"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestComponentPropertiesUseAssignmentValueAndInvalidateGlyphs(t *testing.T) {
	g := func(local uint32) map[string]any { return map[string]any{"sessionID": uint32(42), "localID": local} }
	bindings := figcodec.ComponentPropertyAssignments([]any{
		map[string]any{"defID": g(1), "value": map[string]any{}, "varValue": map[string]any{"value": map[string]any{"boolValue": false}}},
		map[string]any{"defID": g(2), "value": map[string]any{"textValue": map[string]any{"characters": "候选文字"}}},
	})
	text := figcodec.Node{Kind: "TEXT", Visible: true, Text: "旧文字"}
	scene := &sceneProjection{}
	layer := map[string]any{
		"text": text.Text, "visible": true, "derivedTextHeight": float64(9),
		"componentPropertyReferences": []map[string]string{
			{"propertyId": "42:1", "field": "VISIBLE"}, {"propertyId": "42:2", "field": "TEXT"},
		},
	}
	if _, err := scene.applyInstanceProperties(t.Context(), layer, &text, figcodec.ID{}, bindings, false, componentTextBinding{}); err != nil {
		t.Fatal(err)
	}
	if text.Visible || text.Text != "候选文字" || layer["text"] != text.Text || layer["visible"] != false || layer["derivedTextHeight"] != nil {
		t.Fatalf("赋值没有更新显示值和字形缓存: %+v", layer)
	}
	other := map[string]any{"text": "另一处文字", "componentPropertyReferences": []map[string]string{{"propertyId": "43:2", "field": "TEXT"}}}
	if _, err := scene.applyInstanceProperties(t.Context(), other, &figcodec.Node{}, figcodec.ID{}, bindings, false, componentTextBinding{}); err != nil || other["text"] != "另一处文字" {
		t.Fatalf("赋值跨到了不同定义: %+v / %v", other, err)
	}
}

func TestRealComponentPropertySourcesPassSpecificGate(t *testing.T) {
	for _, sample := range []struct{ name, id string }{
		{"gold-preview.fig", "1:78"},
		{"material3.fig", "50716:11436"},
	} {
		t.Run(sample.name, func(t *testing.T) {
			ctx := t.Context()
			doc := openSceneFixture(t, sample.name)
			scene, err := newSceneProjection(ctx, doc)
			if err != nil {
				t.Fatal(err)
			}
			id, err := figcodec.ParseID(sample.id)
			if err != nil {
				t.Fatal(err)
			}
			node, found := doc.Node(id)
			if !found {
				t.Fatalf("真实属性样例缺少源图层 %s", id)
			}
			layer, err := scene.projectNode(ctx, node, false)
			if err != nil {
				t.Fatal(err)
			}
			refs, _ := layer["componentPropertyReferences"].([]map[string]string)
			assignments, _ := layer["componentPropertyAssignments"].(map[string]string)
			if len(refs) == 0 && len(assignments) == 0 {
				t.Fatalf("源图层 %s 的属性元数据丢失", id)
			}
			if scene.nativeBlock != "" {
				t.Logf("源图层 %s 的独立兼容性限制: %s", id, scene.nativeBlock)
			}
			if scene.nativeBlock == "组件属性实例化" {
				t.Fatalf("源图层 %s 仍被不分类型的组件属性门禁拦截", id)
			}
		})
	}
}

// The nested button and the outer documentation header use the same label. The
// original button has a rich Accordion link. Its placed copy uses the outer plain
// text binding and a node-wide AvatarGroup link. Both layers keep their own claims.
func TestNuxtNestedTextBindingKeepsTheWinningLinkAndCharacterRanges(t *testing.T) {
	doc := openSceneFixture(t, "nuxtui.fig")
	outer := figcodec.ID{Session: 3523, Local: 27640}
	inner := figcodec.ID{Session: 3523, Local: 9217}
	scene := projectFixtureOccurrences(t, doc, outer)
	for _, example := range []struct {
		owner figcodec.ID
		path  string
		rich  bool
	}{
		{outer, "avatar-group", false}, {inner, "accordion", true},
	} {
		owner := scene.nodes[example.owner]
		claims := owner["instanceOverrides"].(map[string]any)["descendants"].(map[string]any)["entries"].([]preparedEntry)
		found := false
		for _, claim := range claims {
			id, err := figcodec.ParseID(claim[0].(string))
			if err != nil {
				t.Fatal(err)
			}
			layer := scene.nodes[id]
			if layer["componentId"] != "1701:65742" || layer["text"] != "Read docs" {
				continue
			}
			want := map[string]any{"hyperlink": map[string]string{"type": "URL", "value": "https://ui.nuxt.com/components/" + example.path}}
			if example.rich {
				want["textDecoration"], want["textDecorationSkipInk"], want["textStyleId"] = "UNDERLINE", true, "1050:17269"
			}
			runs, ok := layer["styleRuns"].([]map[string]any)
			if !ok || len(runs) != 1 || runs[0]["length"] != 9 || !reflect.DeepEqual(runs[0]["style"], want) {
				t.Fatalf("owner %s has wrong placed character range: %v", example.owner, runs)
			}
			var recorded any
			for _, field := range claim[1].(map[string]any)["entries"].([]preparedEntry) {
				if field[0] == "styleRuns" {
					recorded = field[1]
				}
			}
			if !reflect.DeepEqual(recorded, runs) {
				t.Fatalf("owner %s stores a different hyperlink claim: %v", example.owner, recorded)
			}
			found = true
		}
		if !found {
			t.Fatalf("missing real text claim on owner %s", example.owner)
		}
	}
}
