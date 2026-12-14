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
