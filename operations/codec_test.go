package operations

import (
	"bytes"
	"errors"
	"testing"

	"github.com/godeps/gofig"
	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/design"
)

func TestCodecDraftAndSDKShareMutationSemantics(t *testing.T) {
	ctx := t.Context()
	d, err := fig.New(ctx, "page")
	if err != nil {
		t.Fatal(err)
	}
	id, err := d.AddLayer(ctx, fig.LayerSpec{Parent: d.Pages()[0], Kind: "TEXT", Name: "before", Text: "before", FontFamily: "Inter", FontStyle: "Regular", FontSize: 18, Bounds: fig.Bounds{Width: 200, Height: 40}})
	if err != nil {
		t.Fatal(err)
	}
	var src bytes.Buffer
	if err = d.Write(ctx, &src); err != nil {
		t.Fatal(err)
	}
	d, err = fig.Open(ctx, bytes.NewReader(src.Bytes()), int64(src.Len()))
	if err != nil {
		t.Fatal(err)
	}
	a, err := codec.OpenArchive(bytes.NewReader(src.Bytes()), int64(src.Len()))
	if err != nil {
		t.Fatal(err)
	}
	c, err := codec.OpenDocument(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	name, text, size, weight := "after", "changed", float32(22), float32(700)
	ops := []Operation{{Op: "rename", ID: id.String(), Name: &name}, {Op: "set-text", ID: id.String(), Text: &text}, {Op: "set-typography", ID: id.String(), FontSize: &size, FontWeight: &weight}, {Op: "set-fill", ID: id.String(), Color: &design.Color{R: 1, A: 1}}}
	if _, err = ApplyFIG(ctx, d, ops, Options{}); err != nil {
		t.Fatal(err)
	}
	if err = c.Edit(func(draft *codec.Document) error {
		for _, op := range ops {
			if err := ApplyCodecDraft(ctx, draft, op); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got, _ := c.Node(id)
	want, _ := d.Layer(id)
	if got.Name != want.Name || got.Text != want.Text || got.FontStyle != want.FontStyle || got.FontSize != want.FontSize {
		t.Fatalf("SDK and codec disagree: %v %v", got, want)
	}
	var x, y bytes.Buffer
	if err = d.Write(ctx, &x); err != nil {
		t.Fatal(err)
	}
	if err = c.Write(ctx, &y); err != nil {
		t.Fatal(err)
	}
	// The complete serialized FIG is expected to be identical for these
	// literal edits, including the original fields outside the mutation.
	if !bytes.Equal(x.Bytes(), y.Bytes()) {
		t.Fatal("literal mutation produced different FIG")
	}
	if err = ApplyCodecDraft(ctx, c, Operation{Op: "delete", ID: id.String()}); !errors.Is(err, ErrUnsupported) {
		t.Fatal("structural edit was not rejected", err)
	}
	if err = c.Edit(func(draft *codec.Document) error {
		name := "rollback"
		if e := ApplyCodecDraft(ctx, draft, Operation{Op: "rename", ID: id.String(), Name: &name}); e != nil {
			return e
		}
		return ApplyCodecDraft(ctx, draft, Operation{Op: "set-text", ID: "$page", Text: &text})
	}); err == nil {
		t.Fatal("invalid ref accepted")
	}
	after, _ := c.Node(id)
	if after.Name != got.Name {
		t.Fatal("rollback failed")
	}
}
