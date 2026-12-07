package preview

import (
	"errors"
	"testing"

	"github.com/godeps/gofig/codec"
)

func TestNuxtCalendarPaddingMatchesTheCurrentFlowChild(t *testing.T) {
	doc := openEffectFixture(t, "nuxtui")
	ctx := t.Context()
	root := codec.ID{Session: 3528, Local: 54624}
	parentID := codec.ID{Session: 1714, Local: 47663}
	childID := codec.ID{Session: 1714, Local: 47664}
	view := NewLayoutView(doc, nil)
	vars, err := view.styles.Variables(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	rootNode, _ := doc.Node(root)
	scope, err := vars.Scope(ctx, rootNode.Parent)
	if err != nil {
		t.Fatal(err)
	}
	var padding checkedStackPadding
	var child codec.Node
	found := errors.New("matched parent and child")
	err = doc.WalkInstance(ctx, root, func(layer codec.InstanceOccurrence, children func() error) error {
		if layer.Layer.ID == childID && padding.parent != nil {
			child = layer.Layer
			if !padding.checkChild(child) {
				t.Fatalf("child geometry %v %gx%g", child.Transform, child.Width, child.Height)
			}
			return found
		}
		if layer.Layer.ID != root && layer.Layer.ID != parentID {
			return nil
		}
		prev := scope
		defer func() { scope = prev }()
		if layer.Layer.ID == parentID && layer.Layer.Stack.Padding != [4]float32{4, 4, 4, 4} {
			t.Fatalf("template padding %v", layer.Layer.Stack.Padding)
		}
		scope, _, err = view.resolveOccurrenceVariables(ctx, vars, &layer, scope, &padding)
		if err != nil {
			return err
		}
		return children()
	})
	if !errors.Is(err, found) || !padding.checked || padding.parent.Stack.Padding != [4]float32{8, 8, 8, 8} {
		t.Fatalf("unverified Calendar placement: %v", err)
	}
	for _, change := range []func(*codec.Node){
		func(n *codec.Node) { n.Width++ }, func(n *codec.Node) { n.Transform[2]-- }, func(n *codec.Node) { n.Visible = false }, func(n *codec.Node) { n.LayoutAbsolute = true },
	} {
		invalid := child
		change(&invalid)
		if padding.checkChild(invalid) {
			t.Fatal("accepted a stale or out-of-flow child")
		}
	}
	current := *padding.parent
	gap := current
	gap.Stack.Gap++
	var onlyGap checkedStackPadding
	if !onlyGap.acceptParent(current, gap) || onlyGap.checked || !onlyGap.checkChild(child) || !onlyGap.checked {
		t.Fatal("the gap must be checked against the only flow child")
	}
	mixed := gap
	mixed.Stack.Padding[0]++
	var unrelated checkedStackPadding
	if unrelated.acceptParent(current, mixed) {
		t.Fatal("accepted both changed spacing and changed padding as a padding-only placement")
	}
}

func TestPlacedGapNeedsAtMostOneVisibleFlowChild(t *testing.T) {
	a, b := codec.ID{Local: 1}, codec.ID{Local: 2}
	old := codec.Node{Kind: "FRAME", Children: []codec.ID{a, b}, Stack: codec.StackLayout{Direction: "VERTICAL", Gap: 32}}
	next := old
	next.Stack.Gap = 64
	for _, tc := range []struct{ secondVisible, absolute, ok bool }{{false, false, true}, {true, false, false}, {true, true, true}} {
		var check checkedStackPadding
		if !check.acceptParent(old, next) || !check.checkChild(codec.Node{ID: a, Visible: true}) || check.checked {
			t.Fatal("missing sibling was taken as proof")
		}
		if got := check.checkChild(codec.Node{ID: b, Visible: tc.secondVisible, LayoutAbsolute: tc.absolute}); got != tc.ok || check.checked != tc.ok {
			t.Fatalf("unexpected gap admission %v %+v", got, tc)
		}
	}
	old.Children = []codec.ID{a}
	next.Children = old.Children
	var single checkedStackPadding
	if !single.acceptParent(old, next) || !single.checkChild(codec.Node{ID: a, Visible: true}) || !single.checked {
		t.Fatal("spacing changed a single flow child's placement")
	}

}
