package figadapter

import (
	"bytes"
	"errors"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/design"
)

func TestLiteralVariableFIGRoundTrip(t *testing.T) {
	ctx := t.Context()
	d, e := design.New("Palette")
	if e != nil {
		t.Fatal(e)
	}
	page := d.Pages()[0].ID
	// Make a separate owner page, with an alias and an unused sparse mode.
	other, e := d.Add(design.Node{Type: "PAGE", Name: "Tokens", Order: 1})
	if e != nil {
		t.Fatal(e)
	}
	base, dark := design.Color{R: 1, A: 1}, design.Color{B: 1, A: .5}
	n := float32(120)
	label := "Title"
	e = d.Edit(ctx, func(x *design.Document) error {
		a, _ := x.Node(page)
		if e := a.SetVariables(design.Variables{"accent": {Alias: &design.VariableRef{Page: other, Name: "color"}}}); e != nil {
			return e
		}
		if e := x.Update(a); e != nil {
			return e
		}
		b, _ := x.Node(other)
		if e := b.SetVariables(design.Variables{"color": {Color: &base}, "width": {Number: &n}, "label": {Text: &label}}); e != nil {
			return e
		}
		if e := b.SetVariableModes(design.VariableModes{Active: "Dark", Modes: map[string]design.Variables{"Dark": {"color": {Color: &dark}}, "Empty": {}}}); e != nil {
			return e
		}
		return x.Update(b)
	})
	if e != nil {
		t.Fatal(e)
	}
	r := design.Node{Type: "RECTANGLE", Parent: page, Name: "Swatch", Width: 120, Height: 30, Fill: &dark}
	if e := r.SetBindings(design.Bindings{"fill": {Page: page, Name: "accent"}, "width": {Page: other, Name: "width"}}); e != nil {
		t.Fatal(e)
	}
	id, e := d.Add(r)
	if e != nil {
		t.Fatal(e)
	}
	tx := design.Node{Type: "TEXT", Parent: page, Order: 1, Name: "Text", Text: label, Font: "Inter", FontStyle: "Regular", FontSize: 16, Width: 90, Height: 25}
	if e := tx.SetBindings(design.Bindings{"text": {Page: other, Name: "label"}}); e != nil {
		t.Fatal(e)
	}
	_, e = d.Add(tx)
	if e != nil {
		t.Fatal(e)
	}
	fig, rep, e := Project(ctx, d, false)
	if e != nil || rep.LossCount != 0 {
		t.Fatalf("project %v %+v", e, rep)
	}
	var buf bytes.Buffer
	if e = fig.Write(ctx, &buf); e != nil {
		t.Fatal(e)
	}
	a, e := codec.OpenArchive(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if e != nil {
		t.Fatal(e)
	}
	reopened, e := codec.OpenDocument(ctx, a)
	if e != nil {
		t.Fatal(e)
	}
	resources, e := reopened.VariableResources(ctx)
	if e != nil || len(resources) != 6 {
		t.Fatalf("resources: %d %v", len(resources), e)
	}
	imported, report, e := Import(ctx, reopened, "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210", false)
	if e != nil || report.LossCount != 0 {
		t.Fatalf("import %v %+v", e, report)
	}
	nativeID := report.IDMapping[rep.IDMapping[id]]
	page2 := report.IDMapping[rep.IDMapping[other]]
	layer, ok := imported.Node(nativeID)
	if !ok {
		t.Fatal("missing imported shape")
	}
	bindings, e := layer.Bindings()
	if e != nil || len(bindings) != 2 {
		t.Fatalf("%+v %v", bindings, e)
	}
	modes, found := imported.Node(page2)
	if !found {
		t.Fatal("missing token page")
	}
	m, err := modes.VariableModes()
	if err != nil || m.Active != "Dark" || len(m.Modes) != 2 || len(m.Modes["Empty"]) != 0 {
		t.Fatalf("%+v %v", m, err)
	}
	m.Active = ""
	if e := imported.SetVariableModes(ctx, page2, m); e != nil {
		t.Fatal(e)
	}
	view, e := imported.ResolveNative(ctx)
	if e != nil {
		t.Fatal(e)
	}
	changed, _ := view.Node(nativeID)
	if changed.Fill == nil || *changed.Fill != base || changed.Width != 120 {
		t.Fatalf("alias or mode not editable %+v", changed)
	}
}

func TestLiteralVariableRejectsDifferentFallback(t *testing.T) {
	ctx := t.Context()
	d, e := design.New("Tokens")
	if e != nil {
		t.Fatal(e)
	}
	page := d.Pages()[0].ID
	blue, red := design.Color{B: 1, A: 1}, design.Color{R: 1, A: 1}
	p, _ := d.Node(page)
	if e = p.SetVariables(design.Variables{"accent": {Color: &blue}}); e != nil {
		t.Fatal(e)
	}
	if e = d.Update(p); e != nil {
		t.Fatal(e)
	}
	r := design.Node{Parent: page, Type: "RECTANGLE", Width: 10, Height: 10, Fill: &red}
	if e = r.SetBindings(design.Bindings{"fill": {Page: page, Name: "accent"}}); e != nil {
		t.Fatal(e)
	}
	if _, e = d.Add(r); e != nil {
		t.Fatal(e)
	}
	if f, _, e := Project(ctx, d, false); !errors.Is(e, ErrLoss) || f != nil {
		t.Fatalf("expected strict loss refusal: %v", e)
	}
	if f, report, e := Project(ctx, d, true); e != nil || f == nil || report.LossCount == 0 {
		t.Fatalf("expected explicit loss: %v %+v", e, report)
	}
}
