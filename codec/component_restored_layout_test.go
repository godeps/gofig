package codec

import (
	"strings"
	"testing"
)

func TestRestoredFooterUsesTheOuterPlacementGeometry(t *testing.T) {
	ctx := t.Context()
	doc, err := OpenDocument(ctx, openFixture(t, "nuxtui"))
	if err != nil {
		t.Fatal(err)
	}
	root := ID{3756, 211254}
	menu := ID{3621, 25429}
	container := ID{1714, 62749}
	label := ID{1714, 62751}
	type item struct {
		x, width, labelX, labelWidth float32
		text                         string
		icons                        bool
	}
	expected := map[ID]item{
		{1714, 64877}: {210, 83, 10, 63, "Roadmap", false},
		{1714, 64879}: {532, 137, 36, 36, "Label", true},
		{1714, 64880}: {665, 137, 36, 36, "Label", true},
	}
	layers := make(map[string]Node)
	walk := func() error {
		return doc.WalkInstance(ctx, root, func(o InstanceOccurrence, children func() error) error {
			layers[o.Path] = o.Layer
			return children()
		})
	}
	if err := walk(); err != nil {
		t.Fatal(err)
	}
	bounds := func(path string, box [4]float32) {
		t.Helper()
		n, ok := layers[path]
		got := [4]float32{n.Transform[2], n.Transform[5], n.Width, n.Height}
		if !ok || got != box {
			t.Errorf("%s bounds %v, want %v", path, got, box)
		}
	}
	for id, want := range expected {
		base := InstancePathKey([]ID{root, menu, id})
		bounds(base, [4]float32{want.x, 0, want.width, 48})
		box := base + "/" + container.String()
		bounds(box, [4]float32{0, 8, want.width, 32})
		main, cross := layers[box].Stack.HugAxes()
		if !main || !cross {
			t.Errorf("%s lost hug axes", box)
		}
		line := base + "/" + label.String()
		bounds(line, [4]float32{want.labelX, 6, want.labelWidth, 20})
		if n := layers[line]; n.Text != want.text || !n.Visible {
			t.Errorf("%s text %q visible %t", line, n.Text, n.Visible)
		}
		for _, child := range []ID{{1714, 62750}, {1714, 62753}, {3621, 28799}} {
			n, ok := layers[base+"/"+child.String()]
			if !ok || n.Visible != want.icons {
				t.Errorf("%s/%s visible %t, want %t", base, child, n.Visible, want.icons)
			}
		}
	}
	// 内层也有尺寸记录，但不能用它代替恢复原主组件的外层 v1 几何证据。
	if err := doc.patchFields(ctx, doc.nodes[root], map[string]any{"derivedSymbolDataLayoutVersion": int32(2)}); err != nil {
		t.Fatal(err)
	}
	if err := walk(); err == nil || !strings.Contains(err.Error(), "缺少有效的派生尺寸和坐标") {
		t.Fatalf("unknown outer layout version: %v", err)
	}
}
