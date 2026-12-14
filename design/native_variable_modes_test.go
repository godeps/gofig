package design

import "testing"

func TestVariableModesAliasesAndRollback(t *testing.T) {
	ctx := t.Context()
	d, err := New("Tokens")
	if err != nil {
		t.Fatal(err)
	}
	a := d.Pages()[0].ID
	b, err := d.Add(Node{Type: "PAGE", Name: "Design"})
	if err != nil {
		t.Fatal(err)
	}
	red, blue := Color{R: 1, A: 1}, Color{B: 1, A: 1}
	v := Variables{"accent": {Color: &red}}
	if err = d.SetVariables(ctx, a, v); err != nil {
		t.Fatal(err)
	}
	alias := Variables{"button": {Alias: &VariableRef{Page: a, Name: "accent"}}, "label": {Alias: &VariableRef{Page: b, Name: "button"}}}
	if err = d.SetVariables(ctx, b, alias); err != nil {
		t.Fatal(err)
	}
	n := Node{Parent: b, Type: "RECTANGLE", Width: 20, Height: 20}
	if err = n.SetBindings(Bindings{"fill": {Page: b, Name: "label"}}); err != nil {
		t.Fatal(err)
	}
	id, err := d.Add(n)
	if err != nil {
		t.Fatal(err)
	}
	check := func(want Color) {
		t.Helper()
		view, e := d.ResolveNative(ctx)
		if e != nil {
			t.Fatal(e)
		}
		got, ok := view.Node(id)
		if !ok || got.Fill == nil || *got.Fill != want {
			t.Fatal("variable resolution", got)
		}
	}
	check(red)
	modes := VariableModes{Active: "dark", Modes: map[string]Variables{"dark": {"accent": {Color: &blue}}}}
	if err = d.SetVariableModes(ctx, a, modes); err != nil {
		t.Fatal(err)
	}
	check(blue)
	before, err := d.Revision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	number := float32(2)
	modes.Modes["bad"] = Variables{"accent": {Number: &number}}
	if err = d.SetVariableModes(ctx, a, modes); err == nil {
		t.Fatal("invalid inactive mode accepted")
	}
	if err = d.SetVariables(ctx, b, Variables{"button": {Alias: &VariableRef{Page: b, Name: "label"}}, "label": {Alias: &VariableRef{Page: b, Name: "button"}}}); err == nil {
		t.Fatal("alias cycle accepted")
	}
	if rev, e := d.Revision(ctx); e != nil || rev != before {
		t.Fatal("invalid mutation committed", e)
	}
	check(blue)
	delete(modes.Modes, "bad")
	modes.Active = ""
	if err = d.SetVariableModes(ctx, a, modes); err != nil {
		t.Fatal(err)
	}
	check(red)
}
