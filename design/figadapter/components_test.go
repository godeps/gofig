package figadapter

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/design"
)

func TestLiteralComponentFIGRoundTrip(t *testing.T) {
	ctx := t.Context()
	d, err := design.New("Library")
	if err != nil {
		t.Fatal(err)
	}
	page := d.Pages()[0].ID
	add := func(n design.Node) string {
		t.Helper()
		id, e := d.Add(n)
		if e != nil {
			t.Fatal(e)
		}
		return id
	}
	def := func(name string, x float32) string {
		n := design.Node{Parent: page, Type: "FRAME", Name: name, X: x, Width: 120, Height: 70, Fill: &design.Color{A: 1}}
		if e := n.SetComponent(design.Component{Definition: true}); e != nil {
			t.Fatal(e)
		}
		return add(n)
	}
	// Outer definitions and the eventual outer placement may precede
	// their referenced component's authored position.
	outer := def("Outer", 160)
	inner := def("Inner", 0)
	label := add(design.Node{Parent: inner, Type: "TEXT", Name: "Label", X: 5, Y: 4, Width: 100, Height: 22, Text: "Original", Font: "Inter", FontStyle: "Regular", FontSize: 16, Fill: &design.Color{R: 1, G: 1, B: 1, A: 1}})
	rect := add(design.Node{Parent: inner, Type: "RECTANGLE", Name: "Badge", X: 10, Y: 35, Width: 30, Height: 20, Fill: &design.Color{R: 1, A: 1}})
	hiddenShape := add(design.Node{Parent: inner, Type: "RECTANGLE", Name: "Hide", X: 50, Y: 35, Width: 20, Height: 20, Fill: &design.Color{R: 1, G: 1, A: 1}})
	nestedText := "Inner edit"
	n := design.Node{Parent: outer, Type: "FRAME", Name: "Nested"}
	if err = n.SetComponent(design.Component{Source: inner, Overrides: map[string]design.ComponentOverride{label: {Text: &nestedText}}}); err != nil {
		t.Fatal(err)
	}
	nested := add(n)
	n = design.Node{Parent: page, Type: "FRAME", Name: "Consumer", X: 320}
	outerText := "Outer override"
	hidden := true
	blue := design.Color{B: 1, A: 1}
	if err = n.SetComponent(design.Component{Source: outer, Overrides: map[string]design.ComponentOverride{nested + "/" + label: {Text: &outerText}, nested + "/" + rect: {Fill: &blue}, nested + "/" + hiddenShape: {Hidden: &hidden}}}); err != nil {
		t.Fatal(err)
	}
	placed := add(n)
	n = design.Node{Parent: page, Type: "FRAME", Name: "Sibling", X: 480}
	if err = n.SetComponent(design.Component{Source: inner}); err != nil {
		t.Fatal(err)
	}
	sibling := add(n)
	before, err := d.Revision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f, r, err := Project(ctx, d, false)
	if err != nil || r.LossCount != 0 {
		t.Fatal(r, err)
	}
	f = reopenFIG(t, f)
	fid := func(id string) codec.ID {
		t.Helper()
		v, ok := r.ResolveNativeID(id)
		if !ok {
			t.Fatal(id)
		}
		out, e := codec.ParseID(v)
		if e != nil {
			t.Fatal(e)
		}
		return out
	}
	if f.NodeCount() != d.NodeCount()+1 {
		t.Fatal("component expanded into source records", f.NodeCount(), d.NodeCount())
	}
	for _, id := range []string{outer, inner} {
		n, _ := f.Node(fid(id))
		if n.Kind != "SYMBOL" {
			t.Fatal("missing native component", n)
		}
	}
	for _, id := range []string{placed, nested, sibling} {
		n, _ := f.Node(fid(id))
		if n.Kind != "INSTANCE" || !n.HasSymbol || len(n.Children) != 0 {
			t.Fatal("missing reference", n)
		}
	}
	gotText := func(owner, path string) (string, bool) {
		t.Helper()
		var text string
		var found bool
		e := f.WalkInstance(ctx, fid(owner), func(o codec.InstanceOccurrence, children func() error) error {
			if o.Path == path {
				text = o.OccurrenceCharacters()
				found = true
			}
			return children()
		})
		if e != nil {
			t.Fatal(e)
		}
		return text, found
	}
	text, ok := gotText(placed, fid(placed).String()+"/"+fid(nested).String()+"/"+fid(label).String())
	if !ok || text != outerText {
		t.Fatal("outer override lost", text)
	}
	text, ok = gotText(nested, fid(nested).String()+"/"+fid(label).String())
	if !ok || text != nestedText {
		t.Fatal("nested override changed", text)
	}
	text, ok = gotText(sibling, fid(sibling).String()+"/"+fid(label).String())
	if !ok || text != "Original" {
		t.Fatal("sibling changed", text)
	}
	src, _ := f.Node(fid(label))
	if src.Text != "Original" {
		t.Fatal("source changed")
	}
	imported, ir, err := Import(ctx, f, strings.Repeat("c7", 32), false)
	if err != nil || ir.LossCount != 0 {
		t.Fatal("strict component import", err, ir)
	}
	nativeID := func(id string) string { return ir.IDMapping[fid(id).String()] }
	instance, _ := imported.Node(nativeID(placed))
	c, err := instance.Component()
	if err != nil || c.Source != nativeID(outer) || len(c.Overrides) != 3 {
		t.Fatal("declarations not preserved", c, err)
	}
	if o := c.Overrides[nativeID(nested)+"/"+nativeID(label)]; o.Text == nil || *o.Text != outerText {
		t.Fatal("nested text path", o)
	}
	if o := c.Overrides[nativeID(nested)+"/"+nativeID(rect)]; o.Fill == nil || *o.Fill != blue {
		t.Fatal("nested fill path", o)
	}
	if o := c.Overrides[nativeID(nested)+"/"+nativeID(hiddenShape)]; o.Hidden == nil || !*o.Hidden {
		t.Fatal("nested visibility", o)
	}
	// Editing the definition changes unoverridden instances, with the
	// original override strings still present on their owners.
	if err = imported.Edit(ctx, func(draft *design.Document) error {
		n, _ := draft.Node(nativeID(label))
		n.Text = "Revised master"
		return draft.Update(n)
	}); err != nil {
		t.Fatal(err)
	}
	v, err := imported.ResolveNative(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ch := v.Children(nativeID(sibling)); len(ch) != 3 || ch[0].Text != "Revised master" {
		t.Fatal("reference did not remain editable", ch)
	}
	f2, r2, err := Project(ctx, imported, false)
	if err != nil || r2.LossCount != 0 {
		t.Fatal("re-export", err, r2)
	}
	if f2.NodeCount() != f.NodeCount() {
		t.Fatal("re-export expanded instances")
	}
	after, err := d.Revision(ctx)
	if err != nil || after != before {
		t.Fatal("projection mutated source", err)
	}
	var raw bytes.Buffer
	if err = imported.WriteArchive(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	re, err := design.OpenArchive(ctx, bytes.NewReader(raw.Bytes()), int64(raw.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = Project(ctx, re, false); err != nil {
		t.Fatal("archive references lost", err)
	}
}

func TestLiteralComponentsRejectUnmappedVariants(t *testing.T) {
	ctx := t.Context()
	d, e := design.New("Page")
	if e != nil {
		t.Fatal(e)
	}
	page := d.Pages()[0].ID
	add := func(n design.Node) string {
		id, e := d.Add(n)
		if e != nil {
			t.Fatal(e)
		}
		return id
	}
	n := design.Node{Parent: page, Type: "FRAME", Width: 20, Height: 20}
	if e = n.SetComponent(design.Component{Definition: true}); e != nil {
		t.Fatal(e)
	}
	a, b := add(n), add(n)
	if e = d.SetComponent(ctx, a, design.Component{Definition: true, Variants: map[string]string{"B": b}}); e != nil {
		t.Fatal(e)
	}
	n = design.Node{Parent: page, Type: "FRAME"}
	if e = n.SetComponent(design.Component{Source: a, Variant: "B"}); e != nil {
		t.Fatal(e)
	}
	add(n)
	if f, r, e := Project(ctx, d, false); !errors.Is(e, ErrLoss) || f != nil || r.LossCount == 0 {
		t.Fatal("variant semantics silently lost", e, r)
	}
	if _, r, e := Project(ctx, d, true); e != nil || r.LossCount == 0 {
		t.Fatal("explicit loss not reported", e, r)
	}
}
