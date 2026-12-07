package canvas

import (
	"encoding/json/jsontext"
	"fmt"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestNativeGetJSXComponentHierarchyRoundTrip(t *testing.T) {
	s := inlineTestSession(t)
	stage := renderInlineTest(t, s, map[string]string{"jsx": `<Section name="Stage" w={500} h={240}>
		<Component name="Standalone"><Rectangle name="Interior" bg="#fc0"/></Component>
		<ComponentSet name="Switch">
			<Component name="State=Off"><Rectangle name="Off light"/></Component>
			<Component name="State=On"><Ellipse name="On light"/></Component>
		</ComponentSet>
		<Instance name="Chosen" of="Switch" State="On" exposed x={201} y={18} opacity={0.7}/>
	</Section>`})
	s.doc, s.layout = writeReopenNativeJSXTest(t, s.doc), nil
	root, _ := s.doc.Node(stage)
	set, _ := s.doc.Node(root.Children[1])
	original, _ := s.doc.Node(root.Children[2])
	if original.MainSymbol != set.Children[1] {
		t.Fatalf("原实例未引用 On 变体: %s", original.MainSymbol)
	}
	reply := readNativeJSXTest(t, s, stage.String())
	element, err := parseDesignJSX(reply.JSX)
	if err != nil || element.tag != "Section" || len(element.children) != 3 ||
		element.children[0].tag != "Component" || element.children[1].tag != "ComponentSet" ||
		element.children[2].tag != "Instance" || element.children[2].props["of"] != original.MainSymbol.String() ||
		element.children[2].props["exposed"] != true || len(element.children[2].children) != 0 {
		t.Fatalf("层级 JSX 错误: %s / %v", reply.JSX, err)
	}
	copyID := renderInlineTest(t, s, map[string]string{"jsx": reply.JSX})
	s.doc, s.layout = writeReopenNativeJSXTest(t, s.doc), nil
	copy, _ := s.doc.Node(copyID)
	copySet, _ := s.doc.Node(copy.Children[1])
	copyInstance, _ := s.doc.Node(copy.Children[2])
	if copy.Kind != "SECTION" || !copySet.ComponentSet || copyInstance.MainSymbol != original.MainSymbol ||
		copyInstance.Opacity != original.Opacity || copyInstance.Transform != original.Transform ||
		copySet.Children[1] == original.MainSymbol {
		t.Fatalf("重导入未保留原变体身份或放置: %+v", copyInstance)
	}
}

func TestNativeGetJSXInstancePropertyAssignment(t *testing.T) {
	s := inlineTestSession(t)
	component := renderInlineTest(t, s, map[string]string{"jsx": `<Component name="Badge">
		<Text name="Label" w={130} h={20} textAutoResize="none">Master</Text>
		<Rectangle name="Swatch" w={25} h={25} bg="#f90"/>
	</Component>`})
	source, _ := s.doc.Node(component)
	label := source.Children[0]
	property := figcodec.ID{Session: 1200, Local: 52}
	guid := map[string]any{"sessionID": property.Session, "localID": property.Local}
	s.doc, s.layout = openMutationFIG(t, queryMetadataFixture(t, writeMutationFIG(t, s), map[figcodec.ID]map[string]any{
		component: {
			"componentPropDefs": []any{map[string]any{
				"id": guid, "name": "Title", "type": "TEXT", "initialValue": map[string]any{
					"textValue": map[string]any{"characters": "Master"},
				},
			}},
		},
		label: {
			"parameterConsumptionMap": map[string]any{"entries": []any{map[string]any{
				"variableField": "TEXT_DATA", "variableData": map[string]any{"dataType": "PROP_REF",
					"value": map[string]any{"propRefValue": map[string]any{"defId": guid}}},
			}}},
		},
	})), nil
	input := fmt.Sprintf(`<Instance name="Placed badge" of=%q Title="Effective &amp; text"/>`, component.String())
	original := renderInlineTest(t, s, map[string]string{"jsx": input})
	reply := readNativeJSXTest(t, s, original.String())
	element, err := parseDesignJSX(reply.JSX)
	if err != nil || element.tag != "Instance" {
		t.Fatalf("实例 JSX: %s / %v", reply.JSX, err)
	}
	props, _ := element.props["properties"].(map[string]any)
	if props[property.String()] != "Effective & text" {
		t.Fatalf("实例赋值丢失: %s", reply.JSX)
	}
	cloned := renderInlineTest(t, s, map[string]string{"jsx": reply.JSX})
	s.doc, s.layout = writeReopenNativeJSXTest(t, s.doc), nil
	node, _ := s.doc.Node(cloned)
	if node.MainSymbol != component {
		t.Fatalf("重新导入错误主组件: %s", node.MainSymbol)
	}
	child := readNativeJSXTest(t, s, cloned.String()+"/"+label.String())
	text, err := parseDesignJSX(child.JSX)
	if err != nil || text.text != "Effective & text" || child.ID != cloned.String()+"/"+label.String() {
		t.Fatalf("重新导入实例的有效属性文本错误: %s / %v", child.JSX, err)
	}
	swatch := cloned.String() + "/" + source.Children[1].String()
	if _, err := s.tool("set_fill", jsontext.Value(fmt.Sprintf(`{"id":%q,"color":"#6274ab"}`, swatch))); err != nil {
		t.Fatal(err)
	}
	s.doc, s.layout = writeReopenNativeJSXTest(t, s.doc), nil
	painted := readNativeJSXTest(t, s, swatch)
	drawing, err := parseDesignJSX(painted.JSX)
	if err != nil || drawing.props["bg"] != "#6274ab" {
		t.Fatalf("有效实例填充错误: %s / %v", painted.JSX, err)
	}

	if _, err := s.tool("update_node", jsontext.Value(fmt.Sprintf(`{"id":%q,"name":"Renamed swatch","opacity":0.44}`, swatch))); err != nil {
		t.Fatal(err)
	}
	withOverrides := readNativeJSXTest(t, s, cloned.String())
	parsed, err := parseDesignJSX(withOverrides.JSX)
	if err != nil {
		t.Fatal(err)
	}
	overrides, _ := parsed.props["overrides"].(map[string]any)
	if overrides["Swatch:name"] != "Renamed swatch" || overrides["Swatch:opacity"] != 0.44 || overrides["Swatch:fills"] == nil {
		t.Fatalf("实例的直接覆盖未按重命名前的名称导出: %s", withOverrides.JSX)
	}
	final := renderInlineTest(t, s, map[string]string{"jsx": withOverrides.JSX})
	s.doc, s.layout = writeReopenNativeJSXTest(t, s.doc), nil
	reimport := readNativeJSXTest(t, s, final.String()+"/"+source.Children[1].String())
	saved, err := parseDesignJSX(reimport.JSX)
	if err != nil || saved.props["name"] != "Renamed swatch" || saved.props["opacity"] != 0.44 || saved.props["bg"] != "#6274ab" {
		t.Fatalf("重新导入改变了直接覆盖: %s / %v", reimport.JSX, err)
	}

}

func TestNativeGetJSXInstanceTextOverridesRoundTrip(t *testing.T) {
	s := inlineTestSession(t)
	component := renderInlineTest(t, s, map[string]string{"jsx": `<Component name="Caption">
		<Text name="Title" font="DejaVu Sans" size={16} w={120} h={36} textAutoResize="none">Master</Text>
	</Component>`})
	master, _ := s.doc.Node(component)
	instance := renderInlineTest(t, s, map[string]string{"jsx": fmt.Sprintf(
		`<Instance of=%q overrides={{"Title:text":"Local label","Title:fontSize":22,"Title:fontWeight":700}}/>`, component.String(),
	)})
	s.doc, s.layout = writeReopenNativeJSXTest(t, s.doc), nil
	reply := readNativeJSXTest(t, s, instance.String())
	element, err := parseDesignJSX(reply.JSX)
	if err != nil {
		t.Fatal(err)
	}
	values, _ := element.props["overrides"].(map[string]any)
	if values["Title:text"] != "Local label" || values["Title:fontSize"] != float64(22) || values["Title:fontWeight"] != float64(700) {
		t.Fatalf("实例文字覆盖没有正确导出: %s", reply.JSX)
	}
	copy := renderInlineTest(t, s, map[string]string{"jsx": reply.JSX})
	s.doc, s.layout = writeReopenNativeJSXTest(t, s.doc), nil
	result := readNativeJSXTest(t, s, copy.String()+"/"+master.Children[0].String())
	child, err := parseDesignJSX(result.JSX)
	if err != nil || child.text != "Local label" || child.props["size"] != float64(22) || child.props["weight"] != "bold" {
		t.Fatalf("实例路径未返回重新导入的有效文字和字体: %s / %v", result.JSX, err)
	}
}
