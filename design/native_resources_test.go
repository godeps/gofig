package design

import (
	"bytes"
	"errors"
	"testing"
)

func TestNativeResourcesAndHistory(t *testing.T) {
	ctx := t.Context()
	d, err := New("Page")
	if err != nil {
		t.Fatal(err)
	}
	page := d.Pages()[0].ID
	var source, title, shape, instance string
	gap := float32(6)
	caption := "Default"
	red := Color{R: 1, A: 1}
	add := func(n Node) string {
		t.Helper()
		id, err := d.Add(n)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	if err := d.SetVariables(ctx, page, Variables{"gap": {Number: &gap}, "caption": {Text: &caption}, "accent": {Color: &red}}); err != nil {
		t.Fatal(err)
	}
	master := Node{Parent: page, Type: "FRAME", Name: "Card", Width: 100, Height: 0}
	if err := master.SetComponent(Component{Definition: true}); err != nil {
		t.Fatal(err)
	}
	if err := master.SetNativeLayout(NativeLayout{Stack: &Stack{Direction: "VERTICAL", HugHeight: true, Padding: [4]float32{4, 5, 4, 5}}}); err != nil {
		t.Fatal(err)
	}
	if err := master.SetBindings(Bindings{"gap": {Page: page, Name: "gap"}}); err != nil {
		t.Fatal(err)
	}
	source = add(master)
	text := Node{Parent: source, Type: "TEXT", Name: "Caption", Width: 90, Height: 20, Text: "base", Font: "Inter", FontStyle: "Regular", FontSize: 14}
	if err := text.SetBindings(Bindings{"text": {Page: page, Name: "caption"}}); err != nil {
		t.Fatal(err)
	}
	title = add(text)
	rect := Node{Parent: source, Type: "RECTANGLE", Name: "Button", Width: 70, Height: 12}
	if err := rect.SetBindings(Bindings{"fill": {Page: page, Name: "accent"}}); err != nil {
		t.Fatal(err)
	}
	shape = add(rect)
	custom := "Instance"
	n := Node{Parent: page, Type: "FRAME", Name: "Card instance", X: 130}
	if err := n.SetComponent(Component{Source: source, Overrides: map[string]ComponentOverride{title: {Text: &custom}}}); err != nil {
		t.Fatal(err)
	}
	instance = add(n)
	view, err := d.ResolveNative(ctx)
	if err != nil {
		t.Fatal(err)
	}
	root, _ := view.Node(instance)
	if root.Height != 46 || root.Width != 100 || root.X != 130 {
		t.Fatal("inherited stack size", root)
	}
	children := view.Children(instance)
	if len(children) != 2 || children[0].Text != "Instance" || children[1].Y != 30 || children[1].Fill == nil || children[1].Fill.R != 1 {
		t.Fatal("bad effective children", children)
	}
	occurrence := children[0].ID
	if view.SourceID(occurrence) != title || view.SourceID(children[1].ID) != shape {
		t.Fatal("occurrence source mapping")
	}
	if _, ok := d.Node(occurrence); ok {
		t.Fatal("virtual child persisted")
	}
	before, err := d.Revision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	if err = d.WriteArchive(ctx, &archive); err != nil {
		t.Fatal(err)
	}
	d, err = OpenArchive(ctx, bytes.NewReader(archive.Bytes()), int64(archive.Len()))
	if err != nil {
		t.Fatal(err)
	}
	after, err := d.Revision(ctx)
	if err != nil || before != after {
		t.Fatal("resource revision changed", err)
	}
	h, err := NewHistory(ctx, d, HistoryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	gap = 10
	caption = "Updated source"
	blue := Color{B: 1, A: 1}
	_, err = h.Edit(ctx, before, func(draft *Document) error {
		n, _ := draft.Node(page)
		if err := n.SetVariables(Variables{"gap": {Number: &gap}, "caption": {Text: &caption}, "accent": {Color: &blue}}); err != nil {
			return err
		}
		return draft.Update(n)
	})
	if err != nil {
		t.Fatal(err)
	}
	view, err = d.ResolveNative(ctx)
	if err != nil {
		t.Fatal(err)
	}
	children = view.Children(instance)
	if children[0].ID != occurrence || children[0].Text != "Instance" || children[1].Y != 34 || children[1].Fill.B != 1 {
		t.Fatal("component update/override", children)
	}
	masterText, _ := view.Node(title)
	if masterText.Text != "Updated source" {
		t.Fatal("variable didn't propagate")
	}
	if _, err = h.Undo(ctx, ""); err != nil {
		t.Fatal(err)
	}
	view, err = d.ResolveNative(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if c := view.Children(instance)[1]; c.Y != 30 || c.Fill.R != 1 {
		t.Fatal("undo didn't restore resource", c)
	}
	if _, err = h.Redo(ctx, ""); err != nil {
		t.Fatal(err)
	}
	rev, err := d.Revision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Reject dangling token references and referenced definition deletion.
	if err = d.SetVariables(ctx, page, Variables{}); err == nil {
		t.Fatal("dangling tokens committed")
	}
	if err = d.Edit(ctx, func(draft *Document) error { return draft.Delete(source) }); err == nil {
		t.Fatal("dangling instance committed")
	}
	if err = d.Edit(ctx, func(draft *Document) error {
		n := Node{Parent: source, Type: "FRAME"}
		if err := n.SetComponent(Component{Source: source}); err != nil {
			return err
		}
		_, err := draft.Add(n)
		return err
	}); err == nil {
		t.Fatal("recursive instance accepted")
	}
	next, err := d.Revision(ctx)
	if err != nil || next != rev {
		t.Fatal("failed edits changed source", err)
	}
	if _, err = h.Undo(ctx, "stale"); !errors.Is(err, ErrRevisionConflict) {
		t.Fatal(err)
	}
}
