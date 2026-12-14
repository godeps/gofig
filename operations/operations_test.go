package operations

import (
	"bytes"
	"errors"
	"testing"

	"github.com/godeps/gofig"
	"github.com/godeps/gofig/design"
)

func ptr[T any](v T) *T { return &v }

func TestSDKTransactions(t *testing.T) {
	ctx := t.Context()
	ops := []Operation{
		{Op: "add", Ref: "frame", Parent: "$page", Kind: "FRAME", Width: ptr(float32(100)), Height: ptr(float32(50))},
		{Op: "add", Ref: "text", Parent: "$frame", Kind: "TEXT", Width: ptr(float32(100)), Height: ptr(float32(30)), Text: ptr("one"), Font: "Inter"},
		{Op: "set-text", ID: "$text", Text: ptr("two")},
	}
	d, err := fig.New(ctx, "page")
	if err != nil {
		t.Fatal(err)
	}
	r, err := ApplyFIG(ctx, d, ops, Options{})
	if err != nil {
		t.Fatal(err)
	}
	id, err := fig.ParseID(r.Refs["text"])
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err = d.Write(ctx, &out); err != nil {
		t.Fatal(err)
	}
	d, err = fig.Open(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	n, ok := d.Layer(id)
	if !ok || n.Text != "two" {
		t.Fatal("FIG edit lost")
	}
	bad := []Operation{{Op: "rename", ID: id.String(), Name: ptr("bad")}, {Op: "delete", ID: "999:999"}}
	if _, err = ApplyFIG(ctx, d, bad, Options{}); err == nil {
		t.Fatal("batch should fail")
	}
	after, _ := d.Layer(id)
	if after.Name != n.Name {
		t.Fatal("FIG rollback failed")
	}
	native, err := design.New("page")
	if err != nil {
		t.Fatal(err)
	}
	r, err = ApplyNative(ctx, native, ops, Options{})
	if err != nil {
		t.Fatal(err)
	}
	item, ok := native.Node(r.Refs["text"])
	if !ok || item.Text != "two" {
		t.Fatal("native edit lost")
	}
	rev, err := native.Revision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	bad = []Operation{{Op: "rename", ID: item.ID, Name: ptr("bad")}, {Op: "set-typography", ID: item.ID, FontWeight: ptr(float32(700))}}
	_, err = ApplyNative(ctx, native, bad, Options{})
	var detail *BatchError
	if !errors.As(err, &detail) || detail.Index != 1 || !errors.Is(err, ErrUnsupported) {
		t.Fatal("native error", err)
	}
	next, err := native.Revision(ctx)
	if err != nil || next != rev {
		t.Fatal("native rollback failed", err)
	}
}

func TestAssetResolverIsExplicit(t *testing.T) {
	d, err := fig.New(t.Context(), "page")
	if err != nil {
		t.Fatal(err)
	}
	_, err = ApplyFIG(t.Context(), d, []Operation{{Op: "add", Parent: "$page", Kind: "RECTANGLE", Width: ptr(float32(10)), Height: ptr(float32(10)), Image: "not-a-path"}}, Options{})
	if err == nil || d.NodeCount() != 2 {
		t.Fatal("missing resolver must roll back", err)
	}
}

func TestNativeAppearanceOperation(t *testing.T) {
	ctx := t.Context()
	d, err := design.New("Page")
	if err != nil {
		t.Fatal(err)
	}
	width, height := float32(60), float32(40)
	ops := []Operation{{Op: "add", Kind: "RECTANGLE", Parent: "$page", Ref: "shape", Width: &width, Height: &height, Appearance: &design.Appearance{Radius: 6}}}
	res, err := ApplyNative(ctx, d, ops, Options{})
	if err != nil {
		t.Fatal(err)
	}
	id := res.Refs["shape"]
	n, ok := d.Node(id)
	if !ok {
		t.Fatal("missing shape")
	}
	a, err := n.Appearance()
	if err != nil || a.Radius != 6 {
		t.Fatal(a, err)
	}
	_, err = ApplyNative(ctx, d, []Operation{{Op: "set-appearance", ID: id, Appearance: &design.Appearance{Hidden: true}}}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	n, _ = d.Node(id)
	a, err = n.Appearance()
	if err != nil || !a.Hidden || a.Radius != 0 {
		t.Fatal("appearance not replaced", a, err)
	}
	f, err := fig.New(ctx, "Page")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ApplyFIG(ctx, f, ops, Options{}); !errors.Is(err, ErrUnsupported) {
		t.Fatal("native-only operation not rejected", err)
	}
}

func TestNativeResourceBatch(t *testing.T) {
	ctx := t.Context()
	d, err := design.New("Page")
	if err != nil {
		t.Fatal(err)
	}
	page := d.Pages()[0].ID
	gap := float32(8)
	res, err := ApplyNative(ctx, d, []Operation{
		{Op: "set-variables", ID: page, Variables: &design.Variables{"gap": {Number: &gap}}},
		{Op: "add", Parent: page, Ref: "frame", Kind: "FRAME", Width: ptr(float32(100)), Height: ptr(float32(40))},
		{Op: "set-layout", ID: "$frame", Layout: &design.NativeLayout{Stack: &design.Stack{Direction: "HORIZONTAL"}}},
		{Op: "set-bindings", ID: "$frame", Bindings: &design.Bindings{"gap": {Page: page, Name: "gap"}}},
		{Op: "add", Parent: "$frame", Ref: "a", Kind: "RECTANGLE", Width: ptr(float32(20)), Height: ptr(float32(20))},
		{Op: "add", Parent: "$frame", Ref: "b", Kind: "RECTANGLE", Width: ptr(float32(20)), Height: ptr(float32(20))},
	}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	v, err := d.ResolveNative(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, ok := v.Node(res.Refs["b"])
	if !ok || b.X != 28 {
		t.Fatal("binding or layout missing", b)
	}
	rev, _ := d.Revision(ctx)
	_, err = ApplyNative(ctx, d, []Operation{{Op: "set-variables", ID: page, Variables: &design.Variables{}}}, Options{})
	after, _ := d.Revision(ctx)
	if err == nil || rev != after {
		t.Fatal("dangling resource not rolled back", err)
	}
}

func TestNativeVariableModeOperation(t *testing.T) {
	ctx := t.Context()
	d, err := design.New("Page")
	if err != nil {
		t.Fatal(err)
	}
	page := d.Pages()[0].ID
	base := float32(10)
	dark := float32(20)
	vars := design.Variables{"size": {Number: &base}}
	modes := design.VariableModes{Active: "dark", Modes: map[string]design.Variables{"dark": {"size": {Number: &dark}}}}
	ops := []Operation{
		{Op: "set-variables", ID: page, Variables: &vars},
		{Op: "set-variable-modes", ID: page, VariableModes: &modes},
		{Op: "add", Kind: "RECTANGLE", Parent: page, Ref: "rect", Width: ptr(float32(1)), Height: ptr(float32(1)), Bindings: &design.Bindings{"width": {Page: page, Name: "size"}}},
	}
	res, err := ApplyNative(ctx, d, ops, Options{})
	if err != nil {
		t.Fatal(err)
	}
	v, err := d.ResolveNative(ctx)
	if err != nil {
		t.Fatal(err)
	}
	n, ok := v.Node(res.Refs["rect"])
	if !ok || n.Width != 20 {
		t.Fatal("mode was not applied", n)
	}
	if err = Validate(Operation{Op: "set-variable-modes", ID: page}); err == nil {
		t.Fatal("missing value accepted")
	}
	f, err := fig.New(ctx, "Page")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ApplyFIG(ctx, f, []Operation{{Op: "set-variable-modes", ID: "$page", VariableModes: &modes}}, Options{}); !errors.Is(err, ErrUnsupported) {
		t.Fatal("FIG accepted native mode operation", err)
	}
}

func TestNativePaintVectorOperations(t *testing.T) {
	ctx := t.Context()
	d, err := design.New("Page")
	if err != nil {
		t.Fatal(err)
	}
	v := design.Vector{Width: 100, Height: 100, Winding: "NONZERO", Vertices: []design.VectorPoint{{X: 0, Y: 0}, {X: 100, Y: 0}, {X: 50, Y: 100}}, Edges: []design.VectorEdge{{Start: 0, End: 1}, {Start: 1, End: 2}, {Start: 2, End: 0}}, Loops: [][]uint32{{0, 1, 2}}}
	p := design.PaintStyle{Fills: []design.Paint{{Kind: "SOLID", Color: &design.Color{B: 1, A: 1}}}}
	res, err := ApplyNative(ctx, d, []Operation{{Op: "add", Parent: "$page", Ref: "v", Kind: "VECTOR", Width: ptr(float32(100)), Height: ptr(float32(100)), Vector: &v, Paints: &p}}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	id := res.Refs["v"]
	if _, err = ApplyNative(ctx, d, []Operation{{Op: "set-fill", ID: id, Color: &design.Color{R: 1, A: 1}}}, Options{}); err != nil {
		t.Fatal(err)
	}
	n, _ := d.Node(id)
	style, err := n.PaintStyle()
	if err != nil || len(style.Fills) != 0 || n.Fill == nil || n.Fill.R != 1 {
		t.Fatal("set-fill did not replace advanced paints", n, err)
	}
	rev, _ := d.Revision(ctx)
	v.Edges[0].End = 99
	if _, err = ApplyNative(ctx, d, []Operation{{Op: "set-vector", ID: id, Vector: &v}}, Options{}); err == nil {
		t.Fatal("invalid network committed")
	}
	if next, e := d.Revision(ctx); e != nil || next != rev {
		t.Fatal("rollback changed document", e)
	}
}
