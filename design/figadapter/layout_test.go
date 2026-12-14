package figadapter

import (
	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/design"
	"strings"
	"testing"
)

func TestPortableStackFIGRoundTrip(t *testing.T) {
	ctx := t.Context()
	d, err := design.New("Page")
	if err != nil {
		t.Fatal(err)
	}
	p := d.Pages()[0].ID
	n := design.Node{Parent: p, Type: "FRAME", Width: 180, Height: 60}
	if err = n.SetNativeLayout(design.NativeLayout{Stack: &design.Stack{Direction: "HORIZONTAL", Gap: 10, Padding: [4]float32{5, 10, 5, 10}, Align: "CENTER"}}); err != nil {
		t.Fatal(err)
	}
	frame, err := d.Add(n)
	if err != nil {
		t.Fatal(err)
	}
	a, err := d.Add(design.Node{Parent: frame, Type: "RECTANGLE", Width: 40, Height: 20, Fill: &design.Color{R: 1, A: 1}})
	if err != nil {
		t.Fatal(err)
	}
	n = design.Node{Parent: frame, Type: "RECTANGLE", Width: 0, Height: 10, Fill: &design.Color{B: 1, A: 1}}
	if err = n.SetNativeLayout(design.NativeLayout{Grow: 1, Stretch: true}); err != nil {
		t.Fatal(err)
	}
	b, err := d.Add(n)
	if err != nil {
		t.Fatal(err)
	}
	f, r, err := Project(ctx, d, false)
	if err != nil || r.LossCount != 0 {
		t.Fatal(r, err)
	}
	f = reopenFIG(t, f)
	get := func(id string) codec.Node {
		t.Helper()
		m, ok := r.ResolveNativeID(id)
		if !ok {
			t.Fatal("mapping")
		}
		k, e := codec.ParseID(m)
		if e != nil {
			t.Fatal(e)
		}
		node, ok := f.Node(k)
		if !ok {
			t.Fatal("node")
		}
		return node
	}
	if n := get(frame); n.Stack.Direction != "HORIZONTAL" || n.Stack.Gap != 10 {
		t.Fatal("stack lost", n)
	}
	if n := get(a); n.Transform[2] != 10 || n.Transform[5] != 20 {
		t.Fatal("position lost", n)
	}
	if n := get(b); n.Width != 110 || n.Height != 50 || n.LayoutGrow != 1 || n.LayoutAlign != "STRETCH" {
		t.Fatal("fill lost", n)
	}
	imported, ir, err := Import(ctx, f, strings.Repeat("ef", 32), false)
	if err != nil || ir.LossCount != 0 {
		t.Fatal("strict layout import", err, ir)
	}
	view, err := imported.ResolveNative(ctx)
	if err != nil {
		t.Fatal(err)
	}
	n2, ok := view.Node(ir.IDMapping[get(b).ID.String()])
	if !ok || n2.Width != 110 || n2.Height != 50 {
		t.Fatal("layout round trip", n2)
	}
}
func TestNativeResourceExportRequiresExplicitLoss(t *testing.T) {
	ctx := t.Context()
	d, err := design.New("Page")
	if err != nil {
		t.Fatal(err)
	}
	p := d.Pages()[0].ID
	color := design.Color{R: 1, A: 1}
	if err = d.SetVariables(ctx, p, design.Variables{"accent": {Color: &color}}); err != nil {
		t.Fatal(err)
	}
	n := design.Node{Parent: p, Type: "RECTANGLE", Width: 20, Height: 20}
	if err = n.SetBindings(design.Bindings{"fill": {Page: p, Name: "accent"}}); err != nil {
		t.Fatal(err)
	}
	if _, err = d.Add(n); err != nil {
		t.Fatal(err)
	}
	if f, r, err := Project(ctx, d, false); err != ErrLoss || f != nil || r.LossCount != 2 {
		t.Fatal("loss not reported", r, err)
	}
	if f, r, err := Project(ctx, d, true); err != nil || f == nil || r.LossCount != 2 {
		t.Fatal("explicit materialization failed", r, err)
	}
}
