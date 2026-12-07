package prepare

import (
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestNuxtInputSwapInheritsOnlyUndeclaredVariableBindings(t *testing.T) {
	doc := openSceneFixture(t, "nuxtui.fig")
	root := figcodec.ID{Session: 1706, Local: 44428}
	scene := projectFixtureOccurrences(t, doc, root)
	children, err := preparedChildIDs(scene.nodes[root])
	if err != nil || len(children) != 1 {
		t.Fatalf("真实 Input 组件的子树不可用：%v / %v", children, err)
	}
	input := scene.nodes[children[0]]
	bindings, _ := input["boundVariables"].(map[string]string)
	scales, _ := input["variableBindingScales"].(map[string]float64)
	if input["componentId"] != "1707:29020" || input["itemSpacing"] != float64(8) || scales["itemSpacing"] != 1 ||
		bindings["itemSpacing"] != "1701:39718" || bindings["paddingLeft"] != "1700:33954" {
		t.Fatalf("换件后间距应沿用主组件变量，左右内边距沿用放置声明：%v / %v / %v", input["itemSpacing"], bindings, scales)
	}
}

func TestNuxtNavigationSwapRetainsEnclosingPaddingAndAssignments(t *testing.T) {
	doc := openSceneFixture(t, "nuxtui.fig")
	root := figcodec.ID{Session: 3984, Local: 38204}
	scene := projectFixtureOccurrences(t, doc, root)
	pending := []figcodec.ID{root}
	var items, withExtra int
	for len(pending) != 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		node := scene.nodes[id]
		children, err := preparedChildIDs(node)
		if err != nil {
			t.Fatal(err)
		}
		pending = append(pending, children...)
		if node["componentId"] != "3621:34358" {
			continue
		}
		items++
		bindings, _ := node["boundVariables"].(map[string]string)
		assignments, _ := node["componentPropertyAssignments"].(map[string]string)
		if node["paddingRight"] != float64(0) || bindings["paddingRight"] != "" || assignments["1714:2"] != "true" || assignments["1714:484"] != "false" {
			t.Errorf("导航项 %s 未保留外层内边距和属性：%v / %s / %v", id, node["paddingRight"], bindings["paddingRight"], assignments)
		}
		if assignments["1714:27"] == "true" && assignments["1826:27"] == "true" {
			withExtra++
		}
	}
	if items != 2 || withExtra != 1 {
		t.Fatalf("两个独立放置只应有一个声明附加属性：%d / %d", items, withExtra)
	}
}

func TestNuxtContentNavigationSwapPreservesAnEmptyVariableMap(t *testing.T) {
	doc := openSceneFixture(t, "nuxtui.fig")
	id := figcodec.ID{Session: 3756, Local: 196788}
	s := projectFixtureOccurrences(t, doc, id)
	children, err := preparedChildIDs(s.nodes[id])
	if err != nil || len(children) == 0 {
		t.Fatalf("navigation children: %v, %v", children, err)
	}
	item := s.nodes[children[0]]
	bound, _ := item["boundVariables"].(map[string]string)
	units, _ := item["variableBindingScales"].(map[string]float64)
	if item["componentId"] != "3658:19515" || item["paddingBottom"] != float64(6) || bound["paddingBottom"] != "" {
		t.Fatalf("actual component %v, padding %v, variables %v", item["componentId"], item["paddingBottom"], bound)
	}
	if _, has := units["paddingBottom"]; has {
		t.Fatalf("removed binding retained its scale: %v", units)
	}
}
func TestEmptyVariableListReplacesOnlyItsOwnDeclaration(t *testing.T) {
	const v, p = "variableConsumptionMap", "parameterConsumptionMap"
	group := func(e ...any) map[string]any { return map[string]any{"entries": e} }
	base := map[string]any{v: group("variable"), p: group("parameter")}
	result, reset := inheritedVariableMaps(base, map[string]any{p: group()})
	if !reset || result[v] == nil || result[p] != nil {
		t.Fatalf("unexpected inherited maps %v", result)
	}
	if _, reset := inheritedVariableMaps(base, map[string]any{p: group(), v: group("new")}); reset {
		t.Fatal("a nonempty local declaration must merge unclaimed fields")
	}
	if _, reset := inheritedVariableMaps(base, nil); reset {
		t.Fatal("absent source maps must retain component bindings")
	}
}
