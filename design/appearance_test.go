package design

import (
	"bytes"
	"encoding/json/jsontext"
	"testing"
)

func TestNativeAppearanceRoundTrip(t *testing.T) {
	ctx := t.Context()
	d, err := New("Page")
	if err != nil {
		t.Fatal(err)
	}
	page := d.Pages()[0].ID
	n := Node{Parent: page, Type: "FRAME", Width: 80, Height: 60}
	opacity := float32(.5)
	if err := n.SetAppearance(Appearance{Opacity: &opacity, ClipContent: true}); err != nil {
		t.Fatal(err)
	}
	id, err := d.Add(n)
	if err != nil {
		t.Fatal(err)
	}
	before, err := d.Revision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err = d.WriteArchive(ctx, &b); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenArchive(ctx, bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	got, ok := reopened.Node(id)
	if !ok {
		t.Fatal("node missing")
	}
	a, err := got.Appearance()
	if err != nil || a.Opacity == nil || *a.Opacity != .5 || !a.ClipContent {
		t.Fatal(a, err)
	}
	after, err := reopened.Revision(ctx)
	if err != nil || after != before {
		t.Fatal("revision changed", err)
	}
	// Caller-owned node copies cannot mutate source extension bytes.
	got.Extensions[AppearanceExtension][0] = 'x'
	if err := reopened.Validate(ctx); err != nil {
		t.Fatal("extension aliasing", err)
	}
	invalid, _ := d.Node(id)
	invalid.Extensions[AppearanceExtension] = jsontext.Value(`{"opacity":2}`)
	if err := d.Update(invalid); err == nil {
		t.Fatal("invalid opacity accepted")
	}
	if err := d.SetAppearance(id, Appearance{Radius: 5, ClipContent: true}); err == nil {
		t.Fatal("rounded clip silently accepted")
	}
	if err := d.SetAppearance(id, Appearance{}); err != nil {
		t.Fatal(err)
	}
	cleared, _ := d.Node(id)
	if _, ok := cleared.Extensions[AppearanceExtension]; ok {
		t.Fatal("default appearance not cleared")
	}
}
