//go:build gofig_native && cgo

package preview

import (
	"testing"

	"github.com/godeps/gofig/codec"
)

func TestChangedPaddingMustReproduceAllPlacedGeometry(t *testing.T) {
	ctx := t.Context()
	doc, err := codec.NewDocument(ctx, "checked padding")
	if err != nil {
		t.Fatal(err)
	}
	a, b := codec.ID{Local: 101}, codec.ID{Local: 102}
	before := codec.Node{Kind: "FRAME", HasSize: true, Width: 100, Height: 30, Children: []codec.ID{a, b}, Stack: codec.StackLayout{Direction: "HORIZONTAL", PrimarySize: "FIXED", CounterSize: "FIXED"}}
	next := before
	next.Stack.Padding = [4]float32{3, 0, 0, 6}
	first := codec.Node{ID: a, Kind: "RECTANGLE", Visible: true, HasSize: true, Width: 10, Height: 8, Transform: [6]float32{1, 0, 6, 0, 1, 3}}
	second := first
	second.ID = b
	second.Transform[2] = 16
	for _, delta := range []float32{0, 1} {
		check := checkedStackPadding{doc: doc, ctx: ctx}
		child := second
		child.Transform[2] += delta
		if !check.acceptParent(before, next) || !check.checkChild(child) || check.checked {
			t.Fatal("incomplete geometry accepted")
		}
		if got := check.checkChild(first); got != (delta == 0) || got != check.checked {
			size, boxes, err := doc.MeasureStack(ctx, next, []codec.Node{first, child}, [2]bool{true, true})
			t.Fatalf("position difference %g accepted=%v parent=%+v children=%+v err=%v", delta, got, size, boxes, err)
		}
	}
}

func TestPlacedGapWithSeveralVisibleChildrenRequiresTheirCurrentBoxes(t *testing.T) {
	ctx := t.Context()
	doc, err := codec.NewDocument(ctx, "placed gap")
	if err != nil {
		t.Fatal(err)
	}
	a, b := codec.ID{Local: 1}, codec.ID{Local: 2}
	old := codec.Node{Kind: "FRAME", HasSize: true, Width: 35, Height: 28, Children: []codec.ID{a, b}, Stack: codec.StackLayout{Direction: "VERTICAL", PrimarySize: "RESIZE_TO_FIT", CounterSize: "FIXED", Gap: 12}}
	now := old
	now.Stack.Gap = 8
	first := codec.Node{Kind: "RECTANGLE", ID: a, Visible: true, HasSize: true, Width: 35, Height: 10, Transform: [6]float32{1, 0, 0, 0, 1, 0}}
	for _, offset := range []float32{18, 22} {
		second := first
		second.ID = b
		second.Transform[5] = offset
		c := checkedStackPadding{doc: doc, ctx: ctx}
		if !c.acceptParent(old, now) || !c.checkChild(first) || c.checked || c.checkChild(second) != (offset == 18) {
			t.Fatalf("gap with second position %g accepted incorrectly", offset)
		}
	}
}

func TestChangedPaddingHoldsTheCrossAxisAssignedByTheOuterStack(t *testing.T) {
	ctx := t.Context()
	doc, err := codec.NewDocument(ctx, "交叉轴已分配的自动布局")
	if err != nil {
		t.Fatal(err)
	}
	old := codec.Node{Kind: "FRAME", HasSize: true, Width: 222, Height: 128, LayoutAlign: "STRETCH",
		Stack: codec.StackLayout{Direction: "VERTICAL", PrimarySize: "FIXED", CounterSize: "RESIZE_TO_FIT_WITH_IMPLICIT_SIZE"}}
	var children []codec.Node
	for i := range 5 {
		id := codec.ID{Local: uint32(i + 1)}
		old.Children = append(old.Children, id)
		child := codec.Node{ID: id, Kind: "FRAME", Visible: i < 4, HasSize: true, Width: 202, Height: 32,
			Transform: [6]float32{1, 0, 20, 0, 1, float32(32 * i)}, LayoutAlign: "STRETCH",
			Stack: codec.StackLayout{Direction: "HORIZONTAL", PrimarySize: "FIXED"}}
		if !child.Visible {
			child.Width, child.Transform[2] = 175, 0
		}
		children = append(children, child)
	}
	active := old
	active.Stack.Padding[3] = 20
	for _, tc := range []struct {
		name, direction string
		editOuter       func(*stackAllocation)
		edit            func([]codec.Node)
		want            bool
	}{
		{name: "保留已分配宽度和隐藏项", direction: "VERTICAL", want: true},
		{name: "未分配宽度"},
		{name: "另一轴被分配", direction: "HORIZONTAL"},
		{name: "父容器无法分配缓存宽度", direction: "VERTICAL", editOuter: func(s *stackAllocation) { s.width++ }},
		{name: "父容器的交叉轴由内容决定", direction: "VERTICAL", editOuter: func(s *stackAllocation) { s.layout.CounterSize = "RESIZE_TO_FIT" }},
		{name: "可见项有过时坐标", direction: "VERTICAL", edit: func(c []codec.Node) { c[1].Transform[2]-- }},
		{name: "可见项已变形", direction: "VERTICAL", edit: func(c []codec.Node) { c[1].Transform[0] = 2 }},
		{name: "先前隐藏的子项进入流", direction: "VERTICAL", edit: func(c []codec.Node) { c[4].Visible = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			outer := stackAllocation{layout: codec.StackLayout{Direction: tc.direction}, hasSize: true, width: 222, height: 128}
			if tc.editOuter != nil {
				tc.editOuter(&outer)
			}
			check := checkedStackPadding{doc: doc, ctx: ctx, enclosingStack: outer}
			current := append([]codec.Node(nil), children...)
			if tc.edit != nil {
				tc.edit(current)
			}
			if !check.acceptParent(old, active) {
				t.Fatal("没有收集子项布局")
			}
			for i := len(current) - 1; i >= 0; i-- {
				if got := check.checkChild(current[i]); got != (i > 0 || tc.want) {
					t.Fatalf("第 %d 个子项，得到 %v", i, got)
				}
			}
			if check.checked != tc.want || current[4].Transform[2] != 0 {
				t.Fatalf("核验结果 %v，隐藏项坐标 %v", check.checked, current[4].Transform)
			}
		})
	}
}
