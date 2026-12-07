package prepare

import (
	"math"
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestPreparedOccurrenceChecksDerivedPresentationAgainstEffectiveLayer(t *testing.T) {
	node := figcodec.Node{Kind: "FRAME", StrokeWeight: 4, Radius: 2, Stack: figcodec.StackLayout{Direction: "HORIZONTAL"}}
	layer := map[string]any{
		"strokeWeight": float64(4), "cornerRadius": float64(6), "itemSpacing": float64(12),
		"strokes": []map[string]any{{"visible": true}},
	}
	cache := figcodec.InstanceEdit{CachedPresentation: map[string]any{
		"strokeWeight": float32(4), "cornerRadius": float32(6), "stackSpacing": float32(12), "borderLeftWeight": float32(88),
	}}
	if err := checkDerivedPresentation(layer, node, figcodec.InstanceEdit{}, cache); err != nil {
		t.Fatal(err)
	}
	cache.CachedPresentation["strokeWeight"] = float32(5)
	if err := checkDerivedPresentation(layer, node, figcodec.InstanceEdit{}, cache); err == nil || !strings.Contains(err.Error(), `"strokeWeight"`) {
		t.Fatalf("准备包需定位有效描边差异: %v", err)
	}
	if layer["strokeWeight"] != float64(4) || layer["cornerRadius"] != float64(6) || layer["itemSpacing"] != float64(12) {
		t.Fatal("验证派生缓存改写了审阅图层")
	}
}

func TestGoldListsPreparedOccurrenceUsesSavedLayout(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "gold-preview.fig")
	root := figcodec.ID{Session: 1, Local: 3492}
	layout := map[string]figcodec.Node{}
	if err := doc.WalkInstance(ctx, root, func(o figcodec.InstanceOccurrence, children func() error) error {
		layout[o.Path] = o.Layer
		return children()
	}); err != nil {
		t.Fatal(err)
	}
	scene, err := project(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	layer := scene.nodes[root]
	childLayer := func(parent map[string]any, name string) map[string]any {
		t.Helper()
		for _, key := range parent["childIds"].([]string) {
			id, err := figcodec.ParseID(key)
			if err != nil {
				t.Fatal(err)
			}
			if child := scene.nodes[id]; child["name"] == name {
				return child
			}
		}
		t.Fatalf("浏览器准备包缺少子层 %s", name)
		return nil
	}
	list := childLayer(layer, "_list")
	inline := childLayer(list, "Inline")
	for path, prepared := range map[string]map[string]any{
		"1:3492": layer, "1:3492/1:1080": list, "1:3492/1:1080/1:1068": inline,
	} {
		node, found := layout[path]
		if !found || math.Abs(float64(node.Width)-282.66666) > .001 || node.Height != 24 ||
			prepared["width"] != float64(node.Width) || prepared["height"] != float64(node.Height) ||
			prepared["x"] != float64(node.Transform[2]) || prepared["y"] != float64(node.Transform[5]) {
			t.Fatalf("%s 的已保存放置几何在 Go 与准备包中不同: %+v / %+v", path, node, prepared)
		}
	}
	// Gold 源实例声明间距 15。TS 的对应图层 0:1008 保留该声明，显示值取绑定变量的 8。
	claims := layer["instanceOverrides"].(map[string]any)["descendants"].(map[string]any)["entries"].([]preparedEntry)
	var authored any
	for _, child := range claims {
		if child[0] != inline["id"] {
			continue
		}
		for _, entry := range child[1].(map[string]any)["entries"].([]preparedEntry) {
			if entry[0] == "itemSpacing" {
				authored = entry[1]
			}
		}
	}
	bindings, _ := inline["boundVariables"].(map[string]string)
	if layout["1:3492/1:1080/1:1068"].Stack.Gap != 15 || authored != float64(15) ||
		inline["itemSpacing"] != float64(8) || bindings["itemSpacing"] != "1:717" {
		t.Fatalf("Inline 间距声明、有效值或绑定丢失: %v / %v / %v", authored, inline["itemSpacing"], bindings["itemSpacing"])
	}
}
