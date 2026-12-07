package prepare

import (
	"fmt"
	"reflect"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestPrepareGoldVariableGradientKeepsSourceAnchors(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "gold-preview.fig")
	id := figcodec.ID{Session: 1, Local: 2111}
	node, _ := doc.Node(id)
	project := func() (map[string]any, []map[string]any) {
		t.Helper()
		scene, err := newSceneProjection(ctx, doc)
		if err != nil {
			t.Fatal(err)
		}
		layer, err := scene.projectNode(ctx, node, false)
		if err != nil {
			t.Fatal(err)
		}
		fills, _ := layer["fills"].([]map[string]any)
		if len(fills) != 1 {
			t.Fatal("Gold 准备层缺少真实渐变")
		}
		stops, _ := fills[0]["gradientStops"].([]map[string]any)
		if len(stops) != 13 {
			t.Fatalf("Gold 准备层应保留 13 个锚点，实际 %d", len(stops))
		}
		bindings, _ := layer["boundVariables"].(map[string]string)
		raw, err := doc.Fills(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		for i, stop := range raw[0].Gradient.Stops {
			field := fmt.Sprintf("fills/0/gradientStops/%d/color", i)
			if stop.Binding == nil {
				if _, exists := bindings[field]; exists {
					t.Fatalf("无绑定的锚点 %d 被绑定", i)
				}
				continue
			}
			resource, found := scene.values.index.Resolve(*stop.Binding)
			if !found || bindings[field] != resource.ID.String() {
				t.Fatalf("锚点 %d 的绑定错误: %v", i, bindings[field])
			}
		}
		return fills[0], stops
	}
	before, defaultStops := project()
	resources, err := doc.VariableResources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	index, err := figcodec.IndexVariables(resources)
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.SetVariableMode(ctx, id, figcodec.ID{Session: 1, Local: 8}, figcodec.ID{Session: 38465, Local: 4}, index); err != nil {
		t.Fatal(err)
	}
	node, _ = doc.Node(id)
	after, darkStops := project()
	if !reflect.DeepEqual(before["gradientTransform"], after["gradientTransform"]) ||
		reflect.DeepEqual(defaultStops[2]["color"], darkStops[2]["color"]) {
		t.Fatal("模式应改变锚点颜色并保留渐变坐标")
	}
	for i := range defaultStops {
		if defaultStops[i]["position"] != darkStops[i]["position"] {
			t.Fatalf("锚点 %d 的位置有变化", i)
		}
	}
	raw, err := doc.Fills(ctx, id)
	if err != nil || len(raw) != 1 || !raw[0].StopBindings || raw[0].Gradient == nil || len(raw[0].Gradient.Stops) != 13 || raw[0].Gradient.Stops[2].Binding == nil {
		t.Fatalf("准备场景修改了源渐变绑定: %v", err)
	}
}

func TestNuxtGradientPlacementKeepsItsSavedColorAndLiveBinding(t *testing.T) {
	doc := openSceneFixture(t, "nuxtui.fig")
	id := figcodec.ID{Session: 3576, Local: 7913}
	scene := projectFixtureOccurrences(t, doc, id)
	node := scene.nodes[id]
	field := "fills/0/gradientStops/0/color"
	bindings := node["boundVariables"].(map[string]string)
	if bindings[field] != "1858:68616" || bindings["fills/0/color"] != "" {
		t.Fatalf("此放置只绑定渐变锚点，不绑定整层填充: %v", bindings)
	}
	stopsOf := func(value any) []map[string]any {
		t.Helper()
		fills, _ := value.([]map[string]any)
		if len(fills) != 1 || fills[0]["opacity"] != 0.25 {
			t.Fatalf("错误的渐变填充: %v", fills)
		}
		stops, _ := fills[0]["gradientStops"].([]map[string]any)
		if len(stops) != 2 {
			t.Fatalf("错误的渐变锚点: %v", stops)
		}
		return stops
	}
	live := stopsOf(node["fills"])
	entries := node["instanceOverrides"].(map[string]any)["self"].(map[string]any)["entries"].([]preparedEntry)
	var source []map[string]any
	for _, entry := range entries {
		if entry[0] == "fills" {
			source = stopsOf(entry[1])
		}
	}
	white := map[string]float32{"r": 1, "g": 1, "b": 1, "a": 1}
	cached := map[string]float32{"r": 241.0 / 255, "g": 245.0 / 255, "b": 249.0 / 255, "a": 0.5}
	if len(source) != 2 || !reflect.DeepEqual(live[0]["color"], white) || !reflect.DeepEqual(source[0]["color"], cached) || !reflect.DeepEqual(live[1], source[1]) {
		t.Fatalf("已保存的锚点颜色与实例模式下的实际颜色: %v / %v", source, live)
	}
}
