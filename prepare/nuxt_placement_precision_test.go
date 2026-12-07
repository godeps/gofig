package prepare

import (
	"encoding/json/v2"
	figcodec "github.com/godeps/gofig/codec"
	"testing"
)

func TestNuxtNestedVectorMatchesOriginalCoordinateSpace(t *testing.T) {
	doc := openSceneFixture(t, "nuxtui.fig")
	table := figcodec.ID{Session: 4170, Local: 46480}
	hero := figcodec.ID{Session: 3685, Local: 48374}
	p := projectFixtureOccurrences(t, doc, table, hero)
	var users, icons, rockets int
	for _, n := range p.nodes {
		switch n["componentId"] {
		case "1983:11087", "1983:11088":
			var scale float64
			switch v := n["componentScale"].(type) {
			case float32:
				scale = float64(v)
			case float64:
				scale = v
			}
			if scale < 0.38 || scale > 0.40 {
				continue
			}
			if scale != 0.38930278886013525 {
				t.Errorf("组件 %s 的缩放为 %.17g", n["id"], scale)
			}
			if n["componentId"] == "1983:11087" {
				users++
				scales, _ := n["variableAssignmentScales"].(map[string]float64)
				if scales["width"] != 0.38930278886013525 {
					t.Errorf("变量单位为 %.17g", scales["width"])
				}
				continue
			}
			icons++
			v := n["vectorNetwork"].(map[string]any)["vertices"].([]figcodec.VectorVertex)[0]
			if v.X != 5.4502389326614775 || v.Y != 7.0074503108628505 || n["x"] != 1.9465139999908843 || n["y"] != 1.1679083108901978 {
				t.Errorf("嵌套矢量起点 %v 的网络或平移不符: %v,%v / %v,%v", n["id"], v.X, v.Y, n["x"], n["y"])
			}
		case "1983:11726":
			if n["parentId"] == nil {
				continue
			}
			parent, err := figcodec.ParseID(n["parentId"].(string))
			if err != nil {
				t.Fatal(err)
			}
			if p.nodes[parent]["parentId"] != hero.String() {
				continue
			}
			rockets++
			v := n["vectorNetwork"].(map[string]any)["vertices"].([]figcodec.VectorVertex)[0]
			if v.X != 2 || v.Y != 14.500320434570312 || n["x"] != 2.5 || n["y"] != 1.999755859375 || n["width"] != 19.5 || n["height"] != 19.500320434570312 {
				t.Errorf("火箭图层的矢量和放置边界不符: %v %v / %v %v / %v %v", v.X, v.Y, n["x"], n["y"], n["width"], n["height"])
			}
		}
	}
	if users == 0 || icons == 0 || rockets == 0 {
		t.Fatalf("缺少真实放置: %d/%d/%d", users, icons, rockets)
	}
}

func TestNuxtSidebarScaledMenuAndLabelKeepScenePrecision(t *testing.T) {
	doc := openSceneFixture(t, "nuxtui.fig")
	root := figcodec.ID{Session: 3984, Local: 274116}
	p := projectFixtureOccurrences(t, doc, root)
	n := p.nodes[root]
	for _, key := range []string{"3984:46773", "1706:44365", "1706:44367", "1706:44369", "1706:44370", "1706:44371"} {
		children, err := preparedChildIDs(n)
		if err != nil {
			t.Fatal(err)
		}
		n = nil
		for _, c := range children {
			if p.nodes[c]["componentId"] == key {
				n = p.nodes[c]
				break
			}
		}
		if n == nil {
			t.Fatalf("missing component child %s", key)
		}
		if key == "1706:44367" {
			hint, _ := n["derivedLayout"].(map[string]any)
			const y = 36.66666579246521
			if n["y"] != float64(y) || hint["y"] != float64(y) {
				t.Fatalf("placed y %v, derived y %v; expected %v", n["y"], hint["y"], y)
			}
		}
	}
	raw, err := json.Marshal(n["derivedTextHeight"], preparedJSONOptions)
	if err != nil || string(raw) != "13.333333021799723" {
		t.Fatalf("scaled line bottom %s: %v", raw, err)
	}
}

func TestNuxtPhysicalLabelsKeepRawLineHeight(t *testing.T) {
	doc := openSceneFixture(t, "nuxtui.fig")
	p, err := newSceneProjection(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	for _, local := range []uint32{162101, 161616, 161618, 161625} {
		n, ok := doc.Node(figcodec.ID{Session: 392, Local: local})
		if !ok {
			t.Fatalf("missing physical label %d", local)
		}
		layer, err := p.projectNode(t.Context(), n, true)
		if err != nil {
			t.Fatal(err)
		}
		length, _ := layer["lineHeight"].(map[string]any)
		if length["unit"] != "PERCENT" || length["value"] != float64(139.9999976158142) {
			t.Errorf("%s: unexpected line height %v", n.ID, layer["lineHeight"])
		}
	}
}
