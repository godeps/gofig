package prepare

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/godeps/gofig/bundle"
	figcodec "github.com/godeps/gofig/codec"
)

func TestSlotsFixtureProjectsNativeSlotSemantics(t *testing.T) {
	scene, err := project(t.Context(), openSceneFixture(t, "slots.fig"))
	if err != nil {
		t.Fatal(err)
	}
	if total := len(scene.nodes) + len(scene.staged); total != 100 || scene.diagnostics != 5 {
		t.Fatalf("插槽场景节点或诊断数量不符: %d / %d", total, scene.diagnostics)
	}

	tests := []struct {
		name     string
		instance string
		children []string
	}{
		{name: "default empty", instance: "14:35", children: []string{}},
		{name: "supplied", instance: "14:38", children: []string{"Added text", "Added rectangle"}},
		{name: "default content", instance: "14:46", children: []string{"Default body", "Default image"}},
		{name: "supplied order", instance: "14:51", children: []string{"Inserted first", "Default image", "Added after default"}},
		{name: "assigned empty", instance: "14:62", children: []string{}},
		{name: "reset", instance: "14:69", children: []string{"Default body", "Default image"}},
		{name: "small variant", instance: "14:110", children: []string{"Slot content"}},
		{name: "switched variant", instance: "14:116", children: []string{"Survives variant switch?"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			actual := slotChildNames(t, scene, test.instance)
			if !reflect.DeepEqual(actual, test.children) {
				t.Fatalf("插槽子层不符: %v", actual)
			}
		})
	}

	modified := slotFrame(t, scene, "14:51")
	for _, child := range childLayers(t, scene, modified) {
		if child["componentId"] != nil {
			t.Fatalf("实例拥有的本地内容仍链接组件图层: %v", child["componentId"])
		}
		source, _ := child["source"].(sourceRecord)
		if source.Format != nil || source.ID != nil || len(source.FIG.RawNodeFields) != 0 {
			t.Fatalf("本地内容保留了内部存储身份: %+v", source)
		}
	}

	violations := childLayers(t, scene, slotFrame(t, scene, "14:92"))
	if len(violations) != 5 {
		t.Fatalf("首选项违规示例子层数量不符: %d", len(violations))
	}
	for i, child := range violations {
		want := any("14:23")
		if i == len(violations)-1 {
			want = nil
		}
		if child["componentId"] != want {
			t.Fatalf("插槽内实例的组件身份不符: %v", child["componentId"])
		}
	}

	inner := childLayers(t, scene, slotFrame(t, scene, "14:125"))
	if len(inner) != 1 || inner[0]["name"] != "Card default content" || inner[0]["componentId"] != "14:18" {
		t.Fatalf("嵌套插槽实例身份不符: %+v", inner)
	}
	innerID, _ := inner[0]["id"].(string)
	if actual := slotChildNames(t, scene, innerID); !reflect.DeepEqual(actual, []string{"Default body", "Default image", "Inner added"}) {
		t.Fatalf("嵌套实例插槽内容不符: %v", actual)
	}

	internal := preparedLayer(t, scene, "0:2")
	if children, _ := internal["childIds"].([]string); len(children) != 0 {
		t.Fatalf("内部内容框泄漏到画布: %v", children)
	}
	for _, id := range []string{"14:42", "14:56", "14:67", "14:75", "14:87", "14:97", "14:114", "14:120", "14:133", "14:136"} {
		parsed, err := figcodec.ParseID(id)
		if err != nil {
			t.Fatal(err)
		}
		if scene.nodes[parsed] != nil {
			t.Fatalf("内部内容框 %s 被发布", id)
		}
	}
}

func TestSlotsFixturePreservesDefinitionsReferencesAndAssignments(t *testing.T) {
	scene, err := project(t.Context(), openSceneFixture(t, "slots.fig"))
	if err != nil {
		t.Fatal(err)
	}
	list := preparedLayer(t, scene, "14:25")
	definitions, _ := list["componentPropertyDefinitions"].([]map[string]any)
	if len(definitions) != 1 {
		t.Fatalf("List 插槽定义数量不符: %d", len(definitions))
	}
	wantSettings := map[string]any{
		"minChildren":              uint32(1),
		"maxChildren":              uint32(3),
		"allowPreferredValuesOnly": true,
		"displayEmptyByDefault":    true,
		"stretchChildOnInsert":     true,
	}
	definition := definitions[0]
	if definition["id"] != "14:2" || definition["name"] != "Items" || definition["type"] != "SLOT" ||
		definition["description"] != "Put list items here" ||
		!reflect.DeepEqual(definition["preferredValues"], []string{"dd573203ee6ffb4302ba13e151f637f67afdcd94"}) ||
		!reflect.DeepEqual(definition["slotSettings"], wantSettings) {
		t.Fatalf("List 插槽定义不符: %+v", definition)
	}

	cardSlot := preparedLayer(t, scene, "14:17")
	wantReferences := []map[string]string{{"propertyId": "14:0", "field": "SLOT_CONTENT"}}
	if !reflect.DeepEqual(cardSlot["componentPropertyReferences"], wantReferences) {
		t.Fatalf("插槽图层属性引用不符: %+v", cardSlot["componentPropertyReferences"])
	}
	for _, test := range []struct {
		name        string
		instance    string
		assignments map[string]string
	}{
		{name: "untouched", instance: "14:35", assignments: map[string]string{}},
		{name: "assigned", instance: "14:38", assignments: map[string]string{"14:0": ""}},
		{name: "reset", instance: "14:69", assignments: map[string]string{}},
		{name: "variant", instance: "14:116", assignments: map[string]string{"14:4": ""}},
	} {
		t.Run(test.name, func(t *testing.T) {
			layer := preparedLayer(t, scene, test.instance)
			assignments, _ := layer["componentPropertyAssignments"].(map[string]string)
			if assignments == nil {
				assignments = map[string]string{}
			}
			if !reflect.DeepEqual(assignments, test.assignments) {
				t.Fatalf("组件属性赋值不符: %+v", assignments)
			}
		})
	}
}

func TestMissingSlotSourceRestoresDefaultContents(t *testing.T) {
	doc := openSceneFixture(t, "slots.fig")
	// 这一行原先把 Card 的默认子层替换为三个实例自有子层。
	if err := doc.Delete(t.Context(), figcodec.ID{Session: 14, Local: 56}); err != nil {
		t.Fatal(err)
	}
	scene, err := project(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	if actual := slotChildNames(t, scene, "14:51"); !reflect.DeepEqual(actual, []string{"Default body", "Default image"}) {
		t.Fatalf("缺少内部内容框时的默认子层不符: %v", actual)
	}
	root := preparedLayer(t, scene, "14:51")
	if assignments, _ := root["componentPropertyAssignments"].(map[string]string); len(assignments) != 0 {
		t.Fatalf("失效的插槽赋值仍在实例中: %v", assignments)
	}
}

func TestSlotsFixturePreparedV1AndV2MatchCounts(t *testing.T) {
	source, err := filepath.Abs("../testdata/fixtures/slots.fig")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		write  func(t *testing.T, source, target string) (*bundle.Manifest, error)
		schema string
	}{
		{
			name: "v1",
			write: func(t *testing.T, source, target string) (*bundle.Manifest, error) {
				t.Helper()
				return Prepare(t.Context(), source, target)
			},
			schema: bundle.Schema,
		},
		{
			name: "v2",
			write: func(t *testing.T, source, target string) (*bundle.Manifest, error) {
				t.Helper()
				return PrepareLarge(t.Context(), source, target)
			},
			schema: bundle.LargeSchema,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			manifest, err := test.write(t, source, filepath.Join(t.TempDir(), "output"))
			if err != nil {
				t.Fatal(err)
			}
			if manifest.Schema != test.schema || manifest.TotalNodes != 100 || manifest.Diagnostics.Count != 5 || len(manifest.Pages) != 3 {
				t.Fatalf("插槽准备包清单不符: %+v", manifest)
			}
			if manifest.Pages[1].ID != "0:2" || manifest.Pages[1].NodeCount != 2 || !manifest.Pages[1].InternalOnly {
				t.Fatalf("内部画布目录不符: %+v", manifest.Pages[1])
			}
		})
	}
}

func TestSlotsFixtureRequiresDrawingLayoutForAdmission(t *testing.T) {
	err := CheckCompatibility(t.Context(), openSceneFixture(t, "slots.fig"))
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("静态资格检查应要求补算插槽布局: %v", err)
	}
}

func preparedLayer(t *testing.T, scene *sceneProjection, id string) map[string]any {
	t.Helper()
	parsed, err := figcodec.ParseID(id)
	if err != nil {
		t.Fatal(err)
	}
	layer := scene.nodes[parsed]
	if layer == nil {
		t.Fatalf("缺少准备图层 %s", id)
	}
	return layer
}

func slotFrame(t *testing.T, scene *sceneProjection, instance string) map[string]any {
	t.Helper()
	for _, child := range childLayers(t, scene, preparedLayer(t, scene, instance)) {
		refs, _ := child["componentPropertyReferences"].([]map[string]string)
		for _, ref := range refs {
			if ref["field"] == "SLOT_CONTENT" {
				return child
			}
		}
	}
	t.Fatalf("实例 %s 缺少插槽图层", instance)
	return nil
}

func slotChildNames(t *testing.T, scene *sceneProjection, instance string) []string {
	t.Helper()
	children := childLayers(t, scene, slotFrame(t, scene, instance))
	names := make([]string, 0, len(children))
	for _, child := range children {
		name, _ := child["name"].(string)
		names = append(names, name)
	}
	return names
}

func childLayers(t *testing.T, scene *sceneProjection, parent map[string]any) []map[string]any {
	t.Helper()
	ids, _ := parent["childIds"].([]string)
	children := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		children = append(children, preparedLayer(t, scene, id))
	}
	return children
}
