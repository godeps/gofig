package design

import (
	"testing"
)

func TestNestedComponentsVariantsAndOverrides(t *testing.T) {
	ctx := t.Context()
	d, err := New("Page")
	if err != nil {
		t.Fatal(err)
	}
	page := d.Pages()[0].ID
	add := func(n Node) string {
		t.Helper()
		id, e := d.Add(n)
		if e != nil {
			t.Fatal(e)
		}
		return id
	}
	def := func(name string, w float32) string {
		n := Node{Parent: page, Type: "FRAME", Name: name, Width: w, Height: 30}
		if e := n.SetComponent(Component{Definition: true}); e != nil {
			t.Fatal(e)
		}
		return add(n)
	}
	small, big := def("Small", 60), def("Large", 90)
	txt := func(parent, value string) string {
		return add(Node{Parent: parent, Type: "TEXT", Width: 50, Height: 20, Text: value, Font: "Inter", FontStyle: "Regular", FontSize: 14})
	}
	smallText, bigText := txt(small, "small"), txt(big, "big")
	if err = d.SetComponent(ctx, small, Component{Definition: true, Variants: map[string]string{"large": big, "small": small}}); err != nil {
		t.Fatal(err)
	}
	outer := def("Outer", 120)
	nestedValue := "nested default"
	n := Node{Parent: outer, Type: "FRAME", Name: "Inner"}
	if err = n.SetComponent(Component{Source: small, Variant: "large", Overrides: map[string]ComponentOverride{bigText: {Text: &nestedValue}}}); err != nil {
		t.Fatal(err)
	}
	nested := add(n)
	override := "outer edit"
	n = Node{Parent: page, Type: "FRAME", Name: "Instance", X: 150}
	if err = n.SetComponent(Component{Source: outer, Overrides: map[string]ComponentOverride{nested + "/" + bigText: {Text: &override}}}); err != nil {
		t.Fatal(err)
	}
	inst := add(n)
	v, err := d.ResolveNative(ctx)
	if err != nil {
		t.Fatal(err)
	}
	children := v.Children(inst)
	if len(children) != 1 || children[0].Width != 90 {
		t.Fatal("wrong variant", children)
	}
	leaf := v.Children(children[0].ID)
	if len(leaf) != 1 || leaf[0].Text != override || v.SourceID(leaf[0].ID) != bigText {
		t.Fatal("nested override lost", leaf)
	}
	authoredNested := v.Children(nested)
	if len(authoredNested) != 1 || authoredNested[0].Text != nestedValue {
		t.Fatal("outer override mutated master", authoredNested)
	}
	occurrence := leaf[0].ID
	rev, err := d.Revision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = d.SetComponent(ctx, inst, Component{Source: outer, Overrides: map[string]ComponentOverride{nested + "/" + smallText: {Text: &override}}}); err == nil {
		t.Fatal("invalid variant path accepted")
	}
	if after, e := d.Revision(ctx); e != nil || after != rev {
		t.Fatal("failed override committed", e)
	}
	// A recursive definition is detected when materializing an instance.
	if err = d.SetComponent(ctx, nested, Component{Source: outer}); err == nil {
		t.Fatal("recursive definition accepted")
	}
	if err = d.SetComponent(ctx, nested, Component{Source: small, Variant: "large", Overrides: map[string]ComponentOverride{bigText: {Text: &nestedValue}}}); err != nil {
		t.Fatal(err)
	}
	v, err = d.ResolveNative(ctx)
	if err != nil {
		t.Fatal(err)
	}
	leaf = v.Children(v.Children(inst)[0].ID)
	if leaf[0].ID != occurrence || leaf[0].Text != override {
		t.Fatal("unstable occurrence")
	}
}
