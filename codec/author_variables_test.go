package codec

import (
	"bytes"
	"testing"
)

func TestAuthorVariableCollections(t *testing.T) {
	ctx := t.Context()
	d, e := NewDocument(ctx, "One")
	if e != nil {
		t.Fatal(e)
	}
	p := d.Pages()[0]
	p2, e := d.AddPage(ctx, "Two")
	if e != nil {
		t.Fatal(e)
	}
	key := VariableKey{p2, "actual"}
	ids, e := d.AuthorVariableCollections(ctx, []AuthoredVariableCollection{
		{Page: p, Name: "GoFig Variables", Modes: []string{"Base", "Dark"}, Active: "Dark", Variables: []AuthoredVariable{{Name: "alias", Type: "COLOR", Values: map[string]AuthoredVariableValue{"Base": {Alias: &key}}}}},
		{Page: p2, Name: "GoFig Variables", Modes: []string{"Base", "Dark"}, Active: "Dark", Variables: []AuthoredVariable{{Name: "actual", Type: "COLOR", Values: map[string]AuthoredVariableValue{"Base": {Literal: Color{R: 1, A: 1}}, "Dark": {Literal: Color{B: 1, A: .5}}}}}},
	})
	if e != nil {
		t.Fatal(e)
	}
	var buf bytes.Buffer
	if e = d.Write(ctx, &buf); e != nil {
		t.Fatal(e)
	}
	a, e := OpenArchive(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if e != nil {
		t.Fatal(e)
	}
	d, e = OpenDocument(ctx, a)
	if e != nil {
		t.Fatal(e)
	}
	resources, e := d.VariableResources(ctx)
	if e != nil {
		t.Fatal(e)
	}
	index, e := IndexVariables(resources)
	if e != nil {
		t.Fatal(e)
	}
	r, ok := index.Resource(ids[VariableKey{p, "alias"}])
	if !ok {
		t.Fatal("missing alias")
	}
	scope, e := NewVariableResolver(d, index).Scope(ctx, p)
	if e != nil {
		t.Fatal(e)
	}
	v, e := scope.Value(r)
	if e != nil || v.Value != (Color{B: 1, A: .5}) {
		t.Fatalf("%+v %v", v, e)
	}
	base, e := index.Value(r, nil)
	if e != nil || base.Value != (Color{R: 1, A: 1}) {
		t.Fatalf("%+v %v", base, e)
	}
}

func TestAuthorVariableCollectionsRollback(t *testing.T) {
	ctx := t.Context()
	d, e := NewDocument(ctx, "Cycle")
	if e != nil {
		t.Fatal(e)
	}
	p := d.Pages()[0]
	var before, after bytes.Buffer
	if e = d.Write(ctx, &before); e != nil {
		t.Fatal(e)
	}
	a, b := VariableKey{p, "a"}, VariableKey{p, "b"}
	_, e = d.AuthorVariableCollections(ctx, []AuthoredVariableCollection{{Page: p, Name: "Tokens", Modes: []string{"Base"}, Variables: []AuthoredVariable{
		{Name: "a", Type: "FLOAT", Values: map[string]AuthoredVariableValue{"Base": {Alias: &b}}},
		{Name: "b", Type: "FLOAT", Values: map[string]AuthoredVariableValue{"Base": {Alias: &a}}},
	}}})
	if e == nil {
		t.Fatal("expected alias cycle rejection")
	}
	if e = d.Write(ctx, &after); e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(before.Bytes(), after.Bytes()) {
		t.Fatal("failed edit modified the document")
	}
}
