package canvas

import (
	"encoding/json/v2"
	"github.com/godeps/gofig/codec"
	"testing"
)

func TestPageReviewFullyClippedInstanceDescendants(t *testing.T) {
	ctx := t.Context()
	doc, err := codec.NewDocument(ctx, "Clip")
	if err != nil {
		t.Fatal(err)
	}
	s := nativeSession{ctx: ctx, doc: doc, page: doc.Pages()[0]}
	jsx := `<><Component name="Tile" w={40} h={40} overflow="hidden"><Frame name="Outside" x={60} w={10} h={10} overflow="hidden"><Rectangle name="Ink" w={100} h={100} bg="#e15"/></Frame></Component><Instance of="Tile" name="Placed" overrides={{"Ink:opacity":0.4}}/></>`
	args, _ := json.Marshal(map[string]string{"jsx": jsx})
	if _, err := s.render(args); err != nil {
		t.Fatal(err)
	}
	page, _ := doc.Node(s.page)
	instance := page.Children[1]
	bounds, found, err := s.pageReviewBounds([]codec.ID{instance})
	if err != nil || !found || bounds.Width != 40 || bounds.Height != 40 {
		t.Fatalf("裁切后的实例取景 %v, %v, %v", bounds, found, err)
	}
}
