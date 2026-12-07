package prepare

import (
	"reflect"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestGoldEffectColorVariableProjection(t *testing.T) {
	doc := openSceneFixture(t, "gold-preview.fig")
	style := figcodec.ID{Session: 1, Local: 1603}
	tab := figcodec.ID{Session: 1, Local: 1711}
	parent := figcodec.ID{Session: 1, Local: 1709}
	ctx := t.Context()
	projectEffect := func(id figcodec.ID, occurrence bool, rgb figcodec.Color) sourceRecord {
		t.Helper()
		projection, err := newSceneProjection(ctx, doc)
		if err != nil {
			t.Fatal(err)
		}
		node, _ := doc.Node(id)
		layer, err := projection.projectNode(ctx, node, occurrence)
		if err != nil || projection.nativeBlock != "" {
			t.Fatalf("%s 投影未通过: %s / %v", id, projection.nativeBlock, err)
		}
		if id == tab && layer["effectStyleId"] != style.String() {
			t.Fatalf("共享样式引用错误: %v", layer["effectStyleId"])
		}
		effects, _ := layer["effects"].([]map[string]any)
		want := map[string]any{"r": rgb.R, "g": rgb.G, "b": rgb.B, "a": rgb.A}
		if len(effects) != 1 || !reflect.DeepEqual(effects[0]["color"], want) {
			t.Fatalf("%s 解析后的投影色不符: %+v", id, effects)
		}
		return layer["source"].(sourceRecord)
	}
	light := figcodec.Color{R: 37.0 / 255, G: 99.0 / 255, B: 235.0 / 255, A: 1}
	dark := figcodec.Color{R: 59.0 / 255, G: 130.0 / 255, B: 246.0 / 255, A: 1}
	projectEffect(style, false, light)
	original := projectEffect(tab, true, light)
	resources, err := doc.VariableResources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	index, err := figcodec.IndexVariables(resources)
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.SetVariableMode(ctx, parent, figcodec.ID{Session: 1, Local: 8}, figcodec.ID{Session: 38465, Local: 4}, index); err != nil {
		t.Fatal(err)
	}
	projectEffect(style, false, light)
	edited := projectEffect(tab, true, dark)
	raw, _ := original.FIG.RawNodeFields["effects"].([]any)
	if len(raw) != 1 || raw[0].(map[string]any)["colorVar"] == nil ||
		!reflect.DeepEqual(raw, edited.FIG.RawNodeFields["effects"]) {
		t.Fatal("准备场景的颜色更新改变了归档中的声明或缓存色")
	}
}

func TestProjectedEffectsKeepRealStyleAndEffectFields(t *testing.T) {
	for _, tc := range []struct {
		fixture               string
		node, style           figcodec.ID
		count                 int
		kind                  string
		radius, alpha, spread float32
		behind                bool
	}{
		{"material3.fig", figcodec.ID{Session: 50716, Local: 11404}, figcodec.ID{Session: 50732, Local: 11524}, 2, "DROP_SHADOW", 3, .15, 1, true},
		{"gold-preview.fig", figcodec.ID{Session: 1, Local: 185}, figcodec.ID{}, 1, "DROP_SHADOW", 1, .05, 0, false},
		{"gold-preview.fig", figcodec.ID{Session: 1, Local: 1486}, figcodec.ID{}, 3, "INNER_SHADOW", 4, .25, -1, false},
		{"gold-preview.fig", figcodec.ID{Session: 1, Local: 3462}, figcodec.ID{}, 1, "FOREGROUND_BLUR", 200, 1, 0, true},
	} {
		t.Run(tc.node.String(), func(t *testing.T) {
			doc := openSceneFixture(t, tc.fixture)
			projection, err := newSceneProjection(t.Context(), doc)
			if err != nil {
				t.Fatal(err)
			}
			node, found := doc.Node(tc.node)
			if !found {
				t.Fatalf("缺少原稿样例 %s", tc.node)
			}
			layer, err := projection.projectNode(t.Context(), node, false)
			if err != nil {
				t.Fatal(err)
			}
			effects, _ := layer["effects"].([]map[string]any)
			if len(effects) != tc.count {
				t.Fatalf("效果数不符: %+v", effects)
			}
			stored := layer["source"].(sourceRecord).FIG.RawNodeFields
			if effects[0]["type"] != tc.kind || effects[0]["radius"] != tc.radius || effects[0]["spread"] != tc.spread ||
				effects[0]["color"].(map[string]any)["a"] != tc.alpha || effects[0]["showShadowBehindNode"] != tc.behind || stored["effects"] == nil {
				t.Fatalf("准备包丢失效果属性或源记录: %+v / %+v", effects, stored["effects"])
			}
			if tc.style != (figcodec.ID{}) && layer["effectStyleId"] != tc.style.String() {
				t.Fatalf("准备包丢失效果样式引用: %v", layer["effectStyleId"])
			}
		})
	}
}
