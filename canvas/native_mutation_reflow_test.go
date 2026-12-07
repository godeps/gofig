//go:build gofig_native && cgo

package canvas

import (
	"fmt"
	"path/filepath"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func TestNativeMutationLayoutRoundTrip(t *testing.T) {
	s := openMutationSource(t)
	frame := mutationLayer(t, s, s.selection[0], "FRAME", "Layout", figcodec.Bounds{Width: 300, Height: 200})
	rect := mutationLayer(t, s, frame, "RECTANGLE", "Item", figcodec.Bounds{Width: 50, Height: 20})
	nested := mutationLayer(t, s, frame, "FRAME", "Nested", figcodec.Bounds{Width: 80, Height: 40})
	mutationLayer(t, s, nested, "RECTANGLE", "Hug content", figcodec.Bounds{Width: 30, Height: 10})
	call := func(id figcodec.ID, name, fields string) map[string]any {
		t.Helper()
		return runMutation(t, s, name, fmt.Sprintf(`{"id":%q,%s}`, id.String(), fields))
	}
	call(nested, "set_layout", `"direction":"VERTICAL","spacing":"6","padding":"3"`)
	call(nested, "update_node", `"width":80,"height":40`)
	call(frame, "set_layout", `"direction":"HORIZONTAL","spacing":"9","padding":"10","padding_horizontal":"12","padding_vertical":"6","align":"MIN","counter_align":"CENTER","flow_direction":"RTL"`)
	call(nested, "set_layout_child", `"sizing_horizontal":"HUG","sizing_vertical":"HUG","align_self":"MIN"`)
	now, _ := s.doc.Node(frame)
	inside, _ := s.doc.Node(nested)
	if now.Width != 119 || now.Height != 32 || inside.Width != 36 || inside.Height != 16 || inside.Transform[2] != 12 {
		t.Fatalf("HUG 或 RTL 没有触发预期重排: frame=%+v nested=%+v", now, inside)
	}
	call(frame, "update_node", `"flow_direction":"LTR"`)
	ltr, _ := s.doc.Node(rect)
	if ltr.Transform[2] != 12 {
		t.Fatalf("update_node 修改流向后位置为 %g", ltr.Transform[2])
	}
	call(frame, "update_node", `"flow_direction":"RTL"`)
	rejectMutation(t, s, "set_layout", fmt.Sprintf(`{"id":%q,"padding":-1,"padding_horizontal":4,"padding_vertical":5}`, frame.String()))
	rejectMutation(t, s, "set_layout_child", fmt.Sprintf(`{"id":%q,"grow":"2","sizing_vertical":"HUG"}`, rect.String()))
	call(nested, "set_layout_child", `"sizing_horizontal":"FILL","sizing_vertical":"FILL","grow":"1.5","align_self":"STRETCH"`)
	call(nested, "set_layout_child", `"sizing_horizontal":"FILL"`)
	call(frame, "update_node", `"width":200,"height":100`)
	now, _ = s.doc.Node(frame)
	inside, _ = s.doc.Node(nested)
	if now.Width != 200 || now.Height != 100 || inside.Width != 117 || inside.Height != 88 || inside.LayoutGrow != 1.5 {
		t.Fatalf("FILL、扩张或交叉轴拉伸不符: frame=%+v nested=%+v", now, inside)
	}

	s.selection = []figcodec.ID{rect}
	rejectMutation(t, s, "delete_node", fmt.Sprintf(`{"id":%q}`, rect.String()))
	rejectMutation(t, s, "update_node", fmt.Sprintf(`{"id":%q,"name":"rollback","visible":false}`, rect.String()))
	rejectMutation(t, s, "set_layout_child", fmt.Sprintf(`{"id":%q,"positioning":"ABSOLUTE","grow":1}`, rect.String()))
	s.selection = []figcodec.ID{frame}
	call(rect, "set_layout_child", `"positioning":"ABSOLUTE","align_self":"INHERIT"`)
	saved := openMutationFIG(t, writeMutationFIG(t, s))
	reopened, _ := saved.Node(frame)
	filled, _ := saved.Node(nested)
	absolute, _ := saved.Node(rect)
	if reopened.Stack.Flow != "RTL" || reopened.Stack.Gap != 9 || reopened.Stack.Padding != [4]float32{6, 12, 6, 12} ||
		reopened.Stack.Align != "CENTER" || !absolute.LayoutAbsolute || filled.Width != 176 || filled.Height != 88 {
		t.Fatalf("重开后布局声明或几何不符: frame=%+v filled=%+v absolute=%+v", reopened, filled, absolute)
	}
}

func TestNativeMutationMeasuresOriginalGoldText(t *testing.T) {
	s := openMutationSource(t)
	font, err := filepath.Abs(filepath.Join("..", "testdata", "fonts", "Inter-SemiBold.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	s.backend.Renderer = renderer

	// Gold 原稿中的自由定位标题。单独修改宽度应保留自动高度。
	id := figcodec.ID{Session: 1, Local: 3482}
	original, found := s.doc.Node(id)
	if !found || original.Text != "free" || original.TextFormat.AutoResize != "WIDTH_AND_HEIGHT" {
		t.Fatalf("原始标题不符: %+v", original)
	}
	runMutation(t, s, "update_node", `{"id":"1:3482","width":"100","name":"Edited title","font_size":24,"font_weight":"649","text":"Inter text wraps in its new box"}`)
	saved := openMutationFIG(t, writeMutationFIG(t, s))
	node, _ := saved.Node(id)
	if node.Name != "Edited title" || node.Width != 100 || node.Height <= 73 ||
		node.Text != "Inter text wraps in its new box" || node.FontSize != 24 || node.FontStyle != "Semi Bold" ||
		node.TextFormat.AutoResize != "HEIGHT" {
		t.Fatalf("重开后原稿文字的自动高度、字体或内容不符: %+v", node)
	}
}
