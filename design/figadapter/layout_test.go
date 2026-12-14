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

func TestPortableWrappedRTLFIGRoundTrip(t *testing.T) {
	ctx := t.Context()
	d, err := design.New("Page")
	if err != nil {
		t.Fatal(err)
	}
	page := d.Pages()[0].ID
	stack := design.Stack{Direction: "HORIZONTAL", Gap: 6, CrossGap: 8, Padding: [4]float32{4, 8, 4, 10}, Justify: "CENTER", Align: "MAX", Wrap: true, RTL: true, DistributeLines: true}
	n := design.Node{Parent: page, Type: "FRAME", Width: 120, Height: 130}
	if err = n.SetNativeLayout(design.NativeLayout{Stack: &stack}); err != nil {
		t.Fatal(err)
	}
	id, err := d.Add(n)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, size := range [][2]float32{{60, 20}, {45, 30}, {30, 35}, {50, 15}, {45, 20}} {
		child, e := d.Add(design.Node{Parent: id, Type: "RECTANGLE", Width: size[0], Height: size[1], Fill: &design.Color{R: 1, A: 1}})
		if e != nil {
			t.Fatal(e)
		}
		ids = append(ids, child)
	}
	before, err := d.ResolveNative(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f, r, err := Project(ctx, d, false)
	if err != nil || r.LossCount != 0 {
		t.Fatal(r, err)
	}
	f = reopenFIG(t, f)
	fid, _ := r.ResolveNativeID(id)
	imported, ir, err := Import(ctx, f, strings.Repeat("ea", 32), false)
	if err != nil || ir.LossCount != 0 {
		t.Fatal("strict round trip", ir, err)
	}
	newID := ir.IDMapping[fid]
	got, ok := imported.Node(newID)
	if !ok {
		t.Fatal("missing frame")
	}
	l, err := got.NativeLayout()
	if err != nil || l.Stack == nil || *l.Stack != stack {
		t.Fatal("wrap or RTL lost", l, err)
	}
	after, err := imported.ResolveNative(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, child := range ids {
		a, _ := before.Node(child)
		mapped, _ := r.ResolveNativeID(child)
		b, ok := after.Node(ir.IDMapping[mapped])
		if !ok {
			t.Fatal("missing child")
		}
		if a.X != b.X || a.Y != b.Y || a.Width != b.Width || a.Height != b.Height {
			t.Fatal("layout geometry changed", a, b)
		}
	}
	// Width edit changes wrapping without baking the old positions.
	if err = imported.Edit(ctx, func(draft *design.Document) error { n, _ := draft.Node(newID); n.Width = 220; return draft.Update(n) }); err != nil {
		t.Fatal(err)
	}
	wider, err := imported.ResolveNative(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mapped, _ := r.ResolveNativeID(ids[1])
	a, _ := after.Node(ir.IDMapping[mapped])
	b, _ := wider.Node(ir.IDMapping[mapped])
	if a.X == b.X && a.Y == b.Y {
		t.Fatal("width edit did not reflow")
	}
}

func TestNativeGridFIGRoundTrip(t *testing.T) {
	ctx := t.Context()
	d, err := design.New("Grid")
	if err != nil {
		t.Fatal(err)
	}
	g := design.Grid{Columns: []design.GridTrack{{Sizing: "FIXED", Value: 50}, {Sizing: "FLEX", Value: 1}}, Rows: []design.GridTrack{{Sizing: "HUG"}, {Sizing: "FIXED", Value: 35}}, ColumnGap: 10, RowGap: 8, Padding: [4]float32{4, 5, 6, 7}, HugHeight: true}
	n := design.Node{Parent: d.Pages()[0].ID, Type: "FRAME", Width: 200, Height: 100}
	if err = n.SetNativeLayout(design.NativeLayout{Grid: &g}); err != nil {
		t.Fatal(err)
	}
	root, err := d.Add(n)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for i := 0; i < 3; i++ {
		n = design.Node{Parent: root, Type: "RECTANGLE", Width: 20 + float32(i*5), Height: 24, Fill: &design.Color{R: 1, A: 1}}
		l := design.NativeLayout{}
		if i == 1 {
			l.Cell = &design.GridCell{Column: 2, Row: 1}
			l.Grow = 1
		}
		if i == 2 {
			l.Cell = &design.GridCell{Column: 1, Row: 2, ColumnSpan: 2}
			l.Stretch = true
		}
		if err = n.SetNativeLayout(l); err != nil {
			t.Fatal(err)
		}
		id, e := d.Add(n)
		if e != nil {
			t.Fatal(e)
		}
		ids = append(ids, id)
	}
	before, err := d.ResolveNative(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f, r, err := Project(ctx, d, false)
	if err != nil || r.LossCount != 0 {
		t.Fatal(err, r)
	}
	f = reopenFIG(t, f)
	mapped, _ := r.ResolveNativeID(root)
	gridID, err := codec.ParseID(mapped)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.CheckGridLayout(ctx, gridID); err != nil {
		t.Fatal("shared source grid check", err)
	}
	imported, ir, err := Import(ctx, f, strings.Repeat("ed", 32), false)
	if err != nil || ir.LossCount != 0 {
		t.Fatal("strict grid import", err, ir)
	}
	after, err := imported.ResolveNative(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range append(ids, root) {
		a, _ := before.Node(id)
		figID, _ := r.ResolveNativeID(id)
		b, ok := after.Node(ir.IDMapping[figID])
		if !ok {
			t.Fatal("missing imported grid node")
		}
		if a.X != b.X || a.Y != b.Y || a.Width != b.Width || a.Height != b.Height {
			t.Fatal("grid geometry changed", a, b)
		}
	}
	// Editing the imported frame width must expand the fraction column.
	rID := ir.IDMapping[mapped]
	if err = imported.Edit(ctx, func(draft *design.Document) error { n, _ := draft.Node(rID); n.Width = 300; return draft.Update(n) }); err != nil {
		t.Fatal(err)
	}
	wider, err := imported.ResolveNative(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fID, _ := r.ResolveNativeID(ids[1])
	a, _ := after.Node(ir.IDMapping[fID])
	b, _ := wider.Node(ir.IDMapping[fID])
	if b.Width-a.Width != 100 {
		t.Fatal("fraction track did not grow", a, b)
	}
}
