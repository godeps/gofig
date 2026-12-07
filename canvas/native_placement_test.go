package canvas

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestCanvasRenderPlacementPreservesSiblingOrderAfterSave(t *testing.T) {
	ctx := t.Context()
	doc, err := figcodec.NewDocument(ctx, "Placement")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	s := nativeSession{ctx: ctx, doc: doc, page: page}
	render := func(args map[string]any) map[string]any {
		t.Helper()
		buf, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		reply, err := s.render(jsontext.Value(buf))
		if err != nil {
			t.Fatal(err)
		}
		var v map[string]any
		if err := json.Unmarshal([]byte(reply.Text), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	render(map[string]any{"jsx": `<><Rectangle name="A"/><Rectangle name="C"/></>`})
	b := render(map[string]any{"jsx": `<Rectangle name="B"/>`, "insert_index": 1, "x": 32})
	id, err := figcodec.ParseID(b["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	s.selection = []figcodec.ID{id}
	s.spec.SelectionIDs = []string{id.String()}
	repl := render(map[string]any{"jsx": `<><Rectangle name="B1"/><Ellipse name="B2"/></>`, "replace_id": id.String()})
	if len(repl["siblings"].([]any)) != 1 || repl["name"] != "B1" || repl["type"] != "RECTANGLE" {
		t.Fatal(repl)
	}
	if len(s.selection) != 2 {
		t.Fatalf("fragment replacement lost edit scope: %v", s.selection)
	}
	var out bytes.Buffer
	if err := s.doc.Write(ctx, &out); err != nil {
		t.Fatal(err)
	}
	a, err := figcodec.OpenArchive(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	again, err := figcodec.OpenDocument(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := again.Node(page)
	want := []string{"A", "B1", "B2", "C"}
	if len(p.Children) != len(want) {
		t.Fatal(p.Children)
	}
	for i, id := range p.Children {
		layer, _ := again.Node(id)
		if layer.Name != want[i] || (i == 1 || i == 2) && layer.Transform[2] != 32 {
			t.Fatalf("saved layer %d: %v at %v", i, layer.Name, layer.Transform)
		}
	}
}
