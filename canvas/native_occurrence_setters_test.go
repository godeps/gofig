//go:build gofig_native && cgo

package canvas

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	figrender "github.com/godeps/gofig/render"
)

func TestNativeOccurrenceSettersRoundTrip(t *testing.T) {
	font := os.Getenv("GOFIG_TEST_INTER_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_INTER_FONT 以验证 Inter 的实际排版")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	backend := Native{Renderer: renderer, Font: "Inter"}
	t.Run("Go 创建的组件", func(t *testing.T) {
		author := openOccurrenceSetterSession(t, backend, "")
		occurrenceSetterTool(t, author, "render", map[string]any{"jsx": `<>
		  <Component name="Occurrence Master" x={0} y={0} w={240} h={140}>
		    <Rectangle name="Gradient Chip" x={14} y={12} w={54} h={20} fill="#17324A"/>
		    <Rectangle name="Stroke Chip" x={80} y={12} w={54} h={20} fill="#F0E0D0" stroke="#475889" strokeWidth={2} strokeAlign="center"/>
		    <Text name="Rich Label" x={14} y={44} w={180} h={37} textAutoResize="none" size={16}>Inter occurrence 123?</Text>
		    <Text name="Direction Label" x={14} y={82} w={180} h={23} textAutoResize="none" size={15}>Inter direction 123?</Text>
		    <Text name="Resize Label" x={14} y={108} w={180} h={18} textAutoResize="none" size={15}>Inter wrapped typography long enough to wrap</Text>
		  </Component>
		  <Instance of="Occurrence Master" name="Edited Placement" x={270} y={0}/>
		  <Instance of="Occurrence Master" name="Sibling Placement" x={540} y={0}/>
		</>`})
		testOccurrenceSetters(t, backend, saveOccurrenceSetters(t, author), true)
	})
	if path := os.Getenv("GOFIG_TEST_OCCURRENCE_BASELINE"); path != "" {
		t.Run("原版 Worker 创建的组件", func(t *testing.T) {
			testOccurrenceSetters(t, backend, path, false)
		})
	}
}

func testOccurrenceSetters(t *testing.T, backend Native, input string, expectResize bool) {
	t.Helper()
	baseline := openOccurrenceSetterSession(t, backend, input)
	masterID := findOccurrenceSetterRoot(t, baseline, "Occurrence Master")
	ownerID := findOccurrenceSetterRoot(t, baseline, "Edited Placement")
	siblingID := findOccurrenceSetterRoot(t, baseline, "Sibling Placement")
	master := occurrenceSetterNode(t, baseline, masterID, 2)
	sibling := occurrenceSetterNode(t, baseline, siblingID, 2)
	edited := openOccurrenceSetterSession(t, backend, input, ownerID)
	target := occurrenceSetterNode(t, edited, ownerID, 2)
	id := func(name string) string {
		t.Helper()
		for _, child := range target.Children {
			if child.Name == name && strings.HasPrefix(child.ID, ownerID+"/") {
				return child.ID
			}
		}
		t.Fatalf("未找到 %s 的实例路径", name)
		return ""
	}
	fillID, strokeID := id("Gradient Chip"), id("Stroke Chip")
	labelID, directionID, resizeID := id("Rich Label"), id("Direction Label"), id("Resize Label")
	originalResize := occurrenceSetterNode(t, edited, resizeID, 0)
	occurrenceSetterTool(t, edited, "set_fill", map[string]any{
		"id": fillID, "color": "#123456", "color_end": "#ABCDEF", "gradient": "right-left",
	})
	occurrenceSetterTool(t, edited, "set_stroke", map[string]any{
		"id": strokeID, "color": "#D34E12", "weight": "6.5", "align": "OUTSIDE",
	})
	occurrenceSetterTool(t, edited, "set_text_properties", map[string]any{
		"id": labelID, "align_horizontal": "RIGHT", "align_vertical": "BOTTOM",
		"direction": "RTL", "text_decoration": "UNDERLINE", "auto_resize": "TRUNCATE",
	})
	occurrenceSetterTool(t, edited, "set_text_properties", map[string]any{"id": resizeID, "auto_resize": "HEIGHT"})
	occurrenceSetterTool(t, edited, "update_node", map[string]any{"id": directionID, "text_direction": "RTL"})
	verifyOccurrenceSetterIsolation(t, edited, ownerID, strokeID, directionID, sibling)
	path := saveOccurrenceSetters(t, edited)
	reopened := openOccurrenceSetterSession(t, backend, path)

	for _, s := range []*nativeSession{edited, reopened} {
		fill := occurrenceSetterNode(t, s, fillID, 0).Properties["fills"]
		want := `[{"type":"GRADIENT_LINEAR","opacity":1,"visible":true,"blendMode":"NORMAL","gradientStops":[{"position":0,"color":{"r":0.07058824,"g":0.20392157,"b":0.3372549,"a":1}},{"position":1,"color":{"r":0.67058825,"g":0.8039216,"b":0.9372549,"a":1}}],"gradientTransform":[[-1,0,1],[0,-1,1]]}]`
		var expected any
		if err := json.Unmarshal([]byte(want), &expected); err != nil || !reflect.DeepEqual(fill, expected) {
			t.Fatalf("渐变锚点或方向不符: %v (%v)", fill, err)
		}
		stroke := occurrenceSetterTool(t, s, "get_jsx", map[string]any{"id": strokeID})
		jsx, _ := stroke["jsx"].(string)
		for _, property := range []string{`stroke="#d34e12"`, `strokeWidth={6.5}`, `strokeAlign="outside"`} {
			if !strings.Contains(jsx, property) {
				t.Fatalf("实例描边缺少 %s: %s", property, jsx)
			}
		}
		label := occurrenceSetterNode(t, s, labelID, 0)
		for key, expected := range map[string]string{
			"fontFamily": "Inter", "textAlignHorizontal": "RIGHT", "textAlignVertical": "BOTTOM",
			"textDirection": "RTL", "textDecoration": "UNDERLINE", "textAutoResize": "TRUNCATE",
		} {
			if label.Properties[key] != expected {
				t.Fatalf("实例文字 %s = %v，期望 %v", key, label.Properties[key], expected)
			}
		}
		direction := occurrenceSetterNode(t, s, directionID, 0)
		if direction.Properties["textDirection"] != "RTL" {
			t.Fatalf("update_node 未保存实例文字方向: %v", direction.Properties)
		}
		resize := occurrenceSetterNode(t, s, resizeID, 0)
		if resize.Properties["textAutoResize"] != "HEIGHT" || resize.Width != originalResize.Width ||
			expectResize && resize.Height <= originalResize.Height {
			t.Fatalf("实例自动尺寸未生效: %v，%g x %g", resize.Properties, resize.Width, resize.Height)
		}
	}
	if got := occurrenceSetterNode(t, reopened, masterID, 2); !reflect.DeepEqual(got, master) {
		t.Fatalf("实例覆盖修改了主组件: %+v", got)
	}
	if got := occurrenceSetterNode(t, reopened, siblingID, 2); !reflect.DeepEqual(got, sibling) {
		t.Fatalf("实例覆盖修改了兄弟放置: %+v", got)
	}
	for _, group := range []nativeNodeInfo{master, sibling} {
		for _, node := range append([]nativeNodeInfo{group}, group.Children...) {
			if strings.Contains(node.ID, "/") {
				continue
			}
			before := componentRecordFields(t, baseline.doc, node.ID)
			after := componentRecordFields(t, reopened.doc, node.ID)
			if !reflect.DeepEqual(before, after) {
				t.Fatalf("实例覆盖修改了真实图层记录 %s", node.ID)
			}
		}
	}
	if !reflect.DeepEqual(occurrenceSetterNode(t, edited, ownerID, 2), occurrenceSetterNode(t, reopened, ownerID, 2)) {
		t.Fatal("实例投影在重开后发生变化")
	}
}

func verifyOccurrenceSetterIsolation(
	t *testing.T, s *nativeSession, owner, stroke, label string, sibling nativeNodeInfo,
) {
	t.Helper()
	before, revision := componentRecordFields(t, s.doc, owner), s.revision
	for _, command := range []struct{ name, args string }{
		{"set_fill", `{"id":"` + sibling.Children[0].ID + `","color":"#ff0000"}`},
		{"set_stroke", `{"id":"` + stroke + `","color":"#ff0000","weight":3,"align":"bad"}`},
		{"update_node", `{"id":"` + label + `","x":99,"text_direction":"bad"}`},
	} {
		reply, err := s.Do(Command{Action: "tool", Name: command.name, Args: jsontext.Value(command.args)})
		if err != nil || reply.Error == "" {
			t.Fatalf("%s 接受了无效或越权编辑: %v / %v", command.name, reply, err)
		}
	}
	if s.revision != revision || !reflect.DeepEqual(before, componentRecordFields(t, s.doc, owner)) {
		t.Fatal("被拒绝的编辑改变了实例记录或会话版本")
	}
}

func openOccurrenceSetterSession(t *testing.T, backend Native, input string, selection ...string) *nativeSession {
	t.Helper()
	session, _, err := backend.Open(t.Context(), Spec{
		RunID: "occurrence-setters", InputPath: input, OutputDir: t.TempDir(), MaxSteps: 20, SelectionIDs: selection,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	return session.(*nativeSession)
}

func occurrenceSetterTool(t *testing.T, s *nativeSession, name string, args map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	reply := nativeCall(t, s, Command{Action: "tool", Name: name, Args: jsontext.Value(raw)})
	var result map[string]any
	if err := json.Unmarshal([]byte(reply.Text), &result); err != nil {
		t.Fatalf("%s 返回 %s: %v", name, reply.Text, err)
	}
	return result
}

func saveOccurrenceSetters(t *testing.T, s *nativeSession) string {
	t.Helper()
	nativeCall(t, s, Command{Action: "preview"})
	out := nativeCall(t, s, Command{Action: "finalize"})
	return filepath.Join(s.spec.OutputDir, out.Output.Path)
}

func findOccurrenceSetterRoot(t *testing.T, s *nativeSession, name string) string {
	t.Helper()
	result := occurrenceSetterTool(t, s, "find_nodes", map[string]any{"name": name})
	nodes, _ := result["nodes"].([]any)
	for _, entry := range nodes {
		node, _ := entry.(map[string]any)
		if id, ok := node["id"].(string); ok && node["name"] == name {
			return id
		}
	}
	t.Fatalf("未找到 %s", name)
	return ""
}

func occurrenceSetterNode(t *testing.T, s *nativeSession, id string, depth int) nativeNodeInfo {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"id": id, "depth": depth})
	if err != nil {
		t.Fatal(err)
	}
	reply, err := s.Do(Command{Action: "tool", Name: "get_node", Args: jsontext.Value(raw)})
	if err != nil || reply.Error != "" {
		t.Fatalf("get_node %s 深度 %d: %s / %v", id, depth, reply.Error, err)
	}
	var result nativeNodeInfo
	if err := json.Unmarshal([]byte(reply.Text), &result); err != nil {
		t.Fatal(err)
	}
	return result
}
