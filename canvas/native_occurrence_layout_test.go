//go:build gofig_native && cgo

package canvas

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func TestNativeOccurrenceLayoutPersists(t *testing.T) {
	renderer := instanceStructureRenderer(t)
	original, err := figcodec.NewDocument(t.Context(), "组件布局")
	if err != nil {
		t.Fatal(err)
	}
	page := original.Pages()[0]
	seed := &nativeSession{ctx: t.Context(), doc: original, page: page}
	master := mutationLayer(t, seed, page, "FRAME", "Master", figcodec.Bounds{Width: 300, Height: 160})
	row := mutationLayer(t, seed, master, "FRAME", "Row", figcodec.Bounds{Width: 180, Height: 70})
	first := mutationLayer(t, seed, row, "RECTANGLE", "First", figcodec.Bounds{Width: 30, Height: 14})
	second := mutationLayer(t, seed, row, "RECTANGLE", "Second", figcodec.Bounds{Width: 45, Height: 18})
	if err := original.SetStackLayout(t.Context(), row, figcodec.StackLayout{
		Direction: "HORIZONTAL", PrimarySize: "FIXED", CounterSize: "FIXED",
		Gap: 8, Padding: [4]float32{4, 4, 4, 4},
	}); err != nil {
		t.Fatal(err)
	}
	if err := original.Reflow(t.Context(), row); err != nil {
		t.Fatal(err)
	}
	if err := original.DeclareDesignContainer(t.Context(), master, "SYMBOL", nil, true); err != nil {
		t.Fatal(err)
	}
	place := func(name string, x float32) figcodec.ID {
		t.Helper()
		id := mutationLayer(t, seed, page, "FRAME", name, figcodec.Bounds{X: x, Width: 300, Height: 160})
		if err := original.DeclareDesignContainer(t.Context(), id, "INSTANCE", &master, false); err != nil {
			t.Fatal(err)
		}
		return id
	}
	owner, sibling := place("Owner", 350), place("Sibling", 700)
	source := filepath.Join(t.TempDir(), "seed.fig")
	if err := os.WriteFile(source, writeMutationFIG(t, seed), 0600); err != nil {
		t.Fatal(err)
	}
	rowPath, firstPath := owner.String()+"/"+row.String(), owner.String()+"/"+first.String()
	for _, test := range []struct {
		name, tool, path, fields string
		first, second            [4]float32
	}{
		{
			name: "间距和对齐", tool: "set_layout", path: rowPath,
			fields: `"spacing":17,"padding":7,"align":"CENTER","counter_align":"MAX"`,
			first:  [4]float32{44, 49, 30, 14}, second: [4]float32{91, 45, 45, 18},
		},
		{
			name: "扩张", tool: "set_layout_child", path: firstPath, fields: `"grow":1.5`,
			first: [4]float32{4, 4, 119, 14}, second: [4]float32{131, 4, 45, 18},
		},
		{
			name: "自身对齐", tool: "set_layout_child", path: firstPath, fields: `"align_self":"MAX"`,
			first: [4]float32{4, 52, 30, 14}, second: [4]float32{42, 4, 45, 18},
		},
		{
			name: "填满", tool: "set_layout_child", path: firstPath,
			fields: `"sizing_horizontal":"FILL","sizing_vertical":"FILL"`,
			first:  [4]float32{4, 4, 119, 62}, second: [4]float32{131, 4, 45, 18},
		},
		{
			name: "适应内容", tool: "set_layout_child", path: rowPath,
			fields: `"sizing_horizontal":"HUG","sizing_vertical":"HUG"`,
			first:  [4]float32{4, 4, 30, 14}, second: [4]float32{42, 4, 45, 18},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := openInstanceStructure(t, renderer, source, owner.String())
			for _, id := range []string{master.String(), row.String(), sibling.String() + "/" + row.String()} {
				rejectMutation(t, s, "set_layout", fmt.Sprintf(`{"id":%q,"spacing":71}`, id))
			}
			rejectMutation(t, s, "set_layout", fmt.Sprintf(`{"id":%q,"direction":"VERTICAL","spacing":17}`, rowPath))
			rejectMutation(t, s, "set_layout_child", fmt.Sprintf(`{"id":%q,"positioning":"ABSOLUTE","grow":1}`, firstPath))
			rejectMutation(t, s, "delete_node", fmt.Sprintf(`{"id":%q}`, firstPath))
			rejectMutation(t, s, "reparent_node", fmt.Sprintf(`{"id":%q,"parent_id":%q}`, firstPath, rowPath))
			rejectMutation(t, s, "render", fmt.Sprintf(`{"parent_id":%q,"jsx":"<Rectangle/>"}`, rowPath))
			rejectMutation(t, s, "render", fmt.Sprintf(`{"replace_id":%q,"jsx":"<Rectangle/>"}`, firstPath))

			records := instanceStructureRecords(t, s.doc, master, row, first, second, sibling)
			runMutation(t, s, test.tool, fmt.Sprintf(`{"id":%q,%s}`, test.path, test.fields))
			live := instanceStructureSelection(t, s, owner.String())
			check := func(s *nativeSession) {
				t.Helper()
				target := runMutation(t, s, "get_node", fmt.Sprintf(`{"id":%q,"depth":1}`, rowPath))
				children := target["children"].([]any)
				for i, want := range [][4]float32{test.first, test.second} {
					got := children[i].(map[string]any)
					for j, key := range []string{"x", "y", "width", "height"} {
						if got[key] != float64(want[j]) {
							t.Fatalf("%s 子层 %v %s = %v，期望 %g", rowPath, got["id"], key, got[key], want[j])
						}
					}
				}
				if test.name == "适应内容" && (target["width"] != float64(91) || target["height"] != float64(26)) {
					t.Fatalf("未保留 HUG 尺寸: %+v", target)
				}
			}
			check(s)
			reopened := reopenInstanceStructure(t, s, renderer, owner.String())
			check(reopened)
			if !reflect.DeepEqual(live, instanceStructureSelection(t, reopened, owner.String())) {
				t.Fatal("写回重开后选区的实例树变化")
			}
			if !reflect.DeepEqual(records, instanceStructureRecords(t, reopened.doc, master, row, first, second, sibling)) {
				t.Fatal("写回改变了主组件或第二个实例的 FIG 记录")
			}
		})
	}
}

func TestNativeDefaultSlotStructurePersists(t *testing.T) {
	renderer := instanceStructureRenderer(t)
	const (
		owner = "14:46"
		slot  = owner + "/14:20"
		first = owner + "/14:21"
		image = owner + "/14:22"
	)
	source := filepath.Join("..", "testdata", "fixtures", "slots.fig")
	for _, test := range []struct {
		tool, args string
		want       []string
		height     float64
	}{
		{"delete_node", fmt.Sprintf(`{"id":%q}`, image), []string{"Default body"}, 70},
		{"reparent_node", fmt.Sprintf(`{"id":%q,"parent_id":%q}`, first, slot), []string{"Default body", "Default image"}, 114},
	} {
		t.Run(test.tool, func(t *testing.T) {
			s := openInstanceStructure(t, renderer, source, owner)
			before := instanceStructureRecords(t, s.doc, instanceStructureIDs(t, "14:18", "14:20", "14:21", "14:22", "14:69")...)
			rejectMutation(t, s, "delete_node", `{"id":"14:69/14:22"}`)
			rejectMutation(t, s, "delete_node", `{"id":"14:22"}`)
			rejectMutation(t, s, "reparent_node", fmt.Sprintf(`{"id":%q,"parent_id":"14:69/14:20"}`, first))
			reply := runMutation(t, s, test.tool, test.args)
			if test.tool == "reparent_node" {
				target := runMutation(t, s, "get_node", fmt.Sprintf(`{"id":%q,"depth":0}`, reply["id"]))
				if target["name"] != "Default body" {
					t.Fatalf("移入返回的路径未指向移动子层: %+v", reply)
				}
			}
			check := func(s *nativeSession) map[string]any {
				t.Helper()
				selected := instanceStructureSelection(t, s, owner)
				if selected["height"] != test.height || selected["type"] != "INSTANCE" {
					t.Fatalf("实例根未保持链接或尺寸不符: %+v", selected)
				}
				layer := runMutation(t, s, "get_node", fmt.Sprintf(`{"id":%q,"depth":1}`, slot))
				var children []string
				for _, child := range layer["children"].([]any) {
					info := child.(map[string]any)
					children = append(children, info["name"].(string))
					runMutation(t, s, "get_node", fmt.Sprintf(`{"id":%q,"depth":0}`, info["id"]))
				}
				if !slices.Equal(children, test.want) {
					t.Fatalf("插槽内容 %v，期望 %v", children, test.want)
				}
				return selected
			}
			live := check(s)
			reopened := reopenInstanceStructure(t, s, renderer, owner)
			if !reflect.DeepEqual(live, check(reopened)) {
				t.Fatal("写回重开后默认插槽选区变化")
			}
			after := instanceStructureRecords(t, reopened.doc, instanceStructureIDs(t, "14:18", "14:20", "14:21", "14:22", "14:69")...)
			if !reflect.DeepEqual(before, after) {
				t.Fatal("插槽编辑改变了主组件、默认内容或第二个实例")
			}
		})
	}
}

func TestNativeDefaultSlotLayoutPersists(t *testing.T) {
	renderer := instanceStructureRenderer(t)
	source := filepath.Join("..", "testdata", "fixtures", "slots.fig")
	const owner, slot, body = "14:46", "14:46/14:20", "14:46/14:21"
	for _, test := range []struct {
		name, args string
		x, y       float64
	}{
		{"set_layout", fmt.Sprintf(`{"id":%q,"spacing":17,"padding_horizontal":5,"padding_vertical":8,"align":"CENTER","counter_align":"MAX"}`, slot), 130, 8},
		{"set_layout_child", fmt.Sprintf(`{"id":%q,"align_self":"MAX"}`, body), 135, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := openInstanceStructure(t, renderer, source, owner)
			ids := instanceStructureIDs(t, "14:18", "14:20", "14:21", "14:22", "14:69")
			before := instanceStructureRecords(t, s.doc, ids...)
			runMutation(t, s, test.name, test.args)
			live := instanceStructureSelection(t, s, owner)
			reopened := reopenInstanceStructure(t, s, renderer, owner)
			result := runMutation(t, reopened, "get_node", fmt.Sprintf(`{"id":%q,"depth":0}`, body))
			if result["x"] != test.x || result["y"] != test.y {
				t.Fatalf("重开后的插槽子层坐标为 (%v, %v)", result["x"], result["y"])
			}
			if !reflect.DeepEqual(live, instanceStructureSelection(t, reopened, owner)) ||
				!reflect.DeepEqual(before, instanceStructureRecords(t, reopened.doc, ids...)) {
				t.Fatal("重开后选区或原组件记录变化")
			}
		})
	}
}

func TestNativeClaimedSlotMutationsPersist(t *testing.T) {
	renderer := instanceStructureRenderer(t)
	source := filepath.Join("..", "testdata", "fixtures", "slots.fig")
	const owner, slot = "14:46", "14:46/14:20"
	for _, test := range []struct {
		name   string
		apply  func(*testing.T, *nativeSession, string, string) string
		height float64
	}{
		{"插入并替换", func(t *testing.T, s *nativeSession, body, rectangle string) string {
			t.Helper()
			replaced := runMutation(t, s, "render", fmt.Sprintf(
				`{"replace_id":%q,"parent_id":%q,"jsx":"<Rectangle name=\"Replacement\" w={19} h={11}/>"}`, rectangle, slot))
			id := replaced["id"].(string)
			runMutation(t, s, "set_layout_child", fmt.Sprintf(`{"id":%q,"positioning":"ABSOLUTE","align_self":"CENTER"}`, id))
			check := runMutation(t, s, "get_node", fmt.Sprintf(`{"id":%q,"depth":0}`, body))
			if check["name"] != "Default body" || check["y"] != float64(0) {
				t.Fatalf("替换改变了兄弟层: %+v", check)
			}
			return id
		}, 70},
		{"移动到新容器", func(t *testing.T, s *nativeSession, body, rectangle string) string {
			t.Helper()
			frame := runMutation(t, s, "render", fmt.Sprintf(
				`{"replace_id":%q,"jsx":"<Frame name=\"Container\" w={150} h={60}><Rectangle name=\"Inside\" x={2} y={3} w={12} h={9}/></Frame>"}`, rectangle))
			parent := frame["id"].(string)
			runMutation(t, s, "reparent_node", fmt.Sprintf(`{"id":%q,"parent_id":%q}`, body, parent))
			check := runMutation(t, s, "get_node", fmt.Sprintf(`{"id":%q,"depth":1}`, parent))
			if children := check["children"].([]any); len(children) != 2 ||
				children[1].(map[string]any)["id"] != body {
				t.Fatalf("插槽内移入失败: %+v", check)
			}
			return parent
		}, 115},
		{"子容器方向", func(t *testing.T, s *nativeSession, _, rectangle string) string {
			t.Helper()
			frame := runMutation(t, s, "render", fmt.Sprintf(
				`{"replace_id":%q,"jsx":"<Frame name=\"Box\" w={80} h={50}><Rectangle name=\"A\" w={20} h={10}/><Rectangle name=\"B\" w={15} h={5}/></Frame>"}`, rectangle))
			id := frame["id"].(string)
			runMutation(t, s, "set_layout", fmt.Sprintf(`{"id":%q,"direction":"VERTICAL","spacing":17,"flow_direction":"RTL"}`, id))
			return id
		}, 106},
		{"插槽框间距", func(t *testing.T, s *nativeSession, _, _ string) string {
			t.Helper()
			rejectMutation(t, s, "set_layout", fmt.Sprintf(`{"id":%q,"direction":"HORIZONTAL","flow_direction":"RTL"}`, slot))
			runMutation(t, s, "set_layout", fmt.Sprintf(`{"id":%q,"spacing":17,"padding":5,"align":"MAX"}`, slot))
			return slot
		}, 106},
		{"删除最后一个子层", func(t *testing.T, s *nativeSession, body, rectangle string) string {
			t.Helper()
			runMutation(t, s, "delete_node", fmt.Sprintf(`{"id":%q}`, rectangle))
			runMutation(t, s, "delete_node", fmt.Sprintf(`{"id":%q}`, body))
			return slot
		}, 55},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := openInstanceStructure(t, renderer, source, owner)
			guards := instanceStructureIDs(t, "14:18", "14:19", "14:20", "14:21", "14:22", "14:69")
			before := instanceStructureRecords(t, s.doc, guards...)
			runMutation(t, s, "delete_node", `{"id":"14:46/14:22"}`)
			content := runMutation(t, s, "get_node", fmt.Sprintf(`{"id":%q,"depth":1}`, slot))
			body := content["children"].([]any)[0].(map[string]any)["id"].(string)
			added := runMutation(t, s, "render", fmt.Sprintf(
				`{"parent_id":%q,"jsx":"<Rectangle name=\"Added\" w={17} h={9}/>"}`, slot))
			rectangle := added["id"].(string)
			rejectMutation(t, s, "reparent_node", fmt.Sprintf(`{"id":%q,"parent_id":"14:69/14:20"}`, rectangle))
			rejectMutation(t, s, "render", fmt.Sprintf(`{"replace_id":%q,"parent_id":"14:69/14:20","jsx":"<Rectangle/>"}`, rectangle))
			target := test.apply(t, s, body, rectangle)
			args := fmt.Sprintf(`{"id":%q,"depth":2}`, target)
			liveTarget := runMutation(t, s, "get_node", args)
			live := instanceStructureSelection(t, s, owner)
			if live["height"] != test.height {
				t.Fatalf("实例高度为 %v，期望 %g", live["height"], test.height)
			}
			reopened := reopenInstanceStructure(t, s, renderer, owner)
			if !reflect.DeepEqual(live, instanceStructureSelection(t, reopened, owner)) ||
				!reflect.DeepEqual(liveTarget, runMutation(t, reopened, "get_node", args)) {
				t.Fatal("重开后实例层级、目标或选区变化")
			}
			if !reflect.DeepEqual(before, instanceStructureRecords(t, reopened.doc, guards...)) {
				t.Fatal("插槽后续操作改变了源组件或第二个实例")
			}
			rejectMutation(t, reopened, "render", fmt.Sprintf(`{"parent_id":%q,"jsx":"<Rectangle/>"}`, slot))
		})
	}
}

func instanceStructureRenderer(t *testing.T) *figrender.Renderer {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "testdata", "fonts", "InterVariable.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := figrender.NewRenderer([]string{path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	return renderer
}

func openInstanceStructure(t *testing.T, renderer *figrender.Renderer, input, owner string) *nativeSession {
	t.Helper()
	input, err := filepath.Abs(input)
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := (Native{Renderer: renderer, Font: "Inter"}).Open(t.Context(), Spec{
		InputPath: input, OutputDir: t.TempDir(), SelectionIDs: []string{owner}, MaxSteps: 12,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s.(*nativeSession)
}

func reopenInstanceStructure(t *testing.T, s *nativeSession, renderer *figrender.Renderer, owner string) *nativeSession {
	t.Helper()
	live := nativeCall(t, s, Command{Action: "preview"})
	out := nativeCall(t, s, Command{Action: "finalize"})
	output := filepath.Join(s.spec.OutputDir, out.Output.Path)
	if info, err := os.Stat(output); err != nil || info.Size() == 0 {
		t.Fatalf("FIG 输出缺失: %v", err)
	}
	reopened := openInstanceStructure(t, renderer, output, owner)
	reopenedPreview := nativeCall(t, reopened, Command{Action: "preview"})
	if reopenedPreview.Image.Base64 != live.Image.Base64 {
		t.Fatal("重开后预览变化")
	}
	return reopened
}

func instanceStructureSelection(t *testing.T, s *nativeSession, owner string) map[string]any {
	t.Helper()
	reply := nativeCall(t, s, Command{Action: "tool", Name: "get_selection", Args: jsontext.Value(`{"depth":4}`)})
	var result struct {
		Selection []map[string]any `json:"selection"`
	}
	if err := json.Unmarshal([]byte(reply.Text), &result); err != nil || len(result.Selection) != 1 || result.Selection[0]["id"] != owner {
		t.Fatalf("实例选区不符: %s / %v", reply.Text, err)
	}
	return result.Selection[0]
}

func instanceStructureRecords(t *testing.T, d *figcodec.Document, ids ...figcodec.ID) map[figcodec.ID]map[string][32]byte {
	t.Helper()
	fields := make(map[figcodec.ID]map[string][32]byte, len(ids))
	for _, id := range ids {
		fields[id] = componentRecordFields(t, d, id.String())
	}
	return fields
}

func instanceStructureIDs(t *testing.T, values ...string) []figcodec.ID {
	t.Helper()
	ids := make([]figcodec.ID, len(values))
	for i, value := range values {
		var err error
		ids[i], err = figcodec.ParseID(value)
		if err != nil {
			t.Fatal(err)
		}
	}
	return ids
}
