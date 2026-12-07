package canvas

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestCanvasQueriesUsePublicTypesAndSelectionScope(t *testing.T) {
	ctx := t.Context()
	doc, err := figcodec.NewDocument(ctx, "Candidate")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	parent := page
	var selected figcodec.ID
	for i := range 11 {
		parent, err = doc.AddLayer(ctx, figcodec.LayerSpec{Parent: parent, Kind: "FRAME", Name: fmt.Sprintf("Tray %02d", i), Bounds: figcodec.Bounds{Width: 90, Height: 80}})
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			selected = parent
		}
	}
	fill := figcodec.Color{R: 0.25, B: 0.5, A: 0.8}
	leaf, err := doc.AddLayer(ctx, figcodec.LayerSpec{Parent: parent, Kind: "TEXT", Name: "Title", Text: "Welcome", FontFamily: "Inter", FontStyle: "Bold", FontSize: 23, Solid: &fill, Bounds: figcodec.Bounds{Width: 75, Height: 24}})
	if err != nil {
		t.Fatal(err)
	}
	s := nativeSession{ctx: ctx, doc: doc, page: page, selection: []figcodec.ID{selected}}
	check := func(tool, args string) map[string]any {
		t.Helper()
		reply, err := s.tool(tool, jsontext.Value(args))
		if err != nil {
			t.Fatal(err)
		}
		var v map[string]any
		if err = json.Unmarshal([]byte(reply.Text), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	cut := check("get_node", fmt.Sprintf(`{"id":%q,"depth":-1}`, selected.String()))
	if cut["children"] != nil {
		t.Fatal(cut)
	}
	fraction := check("get_node", fmt.Sprintf(`{"id":%q,"depth":0.5}`, selected.String()))
	if ls, ok := fraction["children"].([]any); !ok || len(ls) != 1 || ls[0].(map[string]any)["children"] != nil {
		t.Fatal(fraction)
	}
	reply := check("get_selection", "{}")
	selection := reply["selection"].([]any)
	if len(selection) != 1 || len(selection[0].(map[string]any)["children"].([]any)) != 1 {
		t.Fatal(reply)
	}
	node := check("get_node", fmt.Sprintf(`{"id":%q}`, selected.String()))
	for i := range 11 {
		children, ok := node["children"].([]any)
		if !ok || len(children) != 1 {
			t.Fatalf("lost tree level %d: %v", i, node)
		}
		node = children[0].(map[string]any)
	}
	if node["id"] != leaf.String() || node["characters"] != "Welcome" || node["fontFamily"] != "Inter" || node["fontSize"] != float64(23) || node["fontWeight"] != float64(700) {
		t.Fatal(node)
	}
	paints := node["fills"].([]any)
	if len(paints) != 1 || paints[0].(map[string]any)["type"] != "SOLID" {
		t.Fatal(paints)
	}
	result := check("find_nodes", `{"name":"TRAY","limit":2}`)
	if result["count"] != float64(11) || result["truncated"] != true || len(result["nodes"].([]any)) != 2 {
		t.Fatal(result)
	}
	all := check("find_nodes", "{}")
	if all["count"] != float64(12) || strings.Contains(fmt.Sprint(all["nodes"]), page.String()+" ") {
		t.Fatal(all)
	}
	if publicNodeKind(figcodec.Node{Kind: "SYMBOL"}) != "COMPONENT" || publicNodeKind(figcodec.Node{Kind: "REGULAR_POLYGON"}) != "POLYGON" {
		t.Fatal("FIG aliases must match the model's find_nodes filters")
	}
}

func TestLargeToolReplyUsesReleasedUTF16Limit(t *testing.T) {
	for _, tc := range []struct{ value, want string }{
		{strings.Repeat("字", 32_000), `"` + strings.Repeat("字", 32_000) + `"`},
		{strings.Repeat("🍊", 32_001), `"` + strings.Repeat("🍊", 31_999) + "�"},
		{strings.Repeat("x", 64_100), `"` + strings.Repeat("x", 63_999)},
	} {
		reply, err := marshalNativeReply(tc.value)
		if err != nil || reply.Text != tc.want {
			t.Fatalf("长文档结果截断错误，实际/期望字节为 %d/%d: %v", len(reply.Text), len(tc.want), err)
		}
	}
}
