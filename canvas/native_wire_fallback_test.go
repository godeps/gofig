package canvas

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestWireFallbackPublicQueriesAndJSXRetainSourceKinds(t *testing.T) {
	ctx := t.Context()
	doc, err := figcodec.NewDocument(ctx, "Fallback")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	s := &nativeSession{ctx: ctx, doc: doc, page: page}
	tests := []struct {
		wire, scene, tag string
		path             bool
	}{
		{"CODE_BLOCK", "RECTANGLE", "Rectangle", false}, {"SLICE", "RECTANGLE", "Rectangle", false},
		{"WIDGET", "RECTANGLE", "Rectangle", false}, {"STAMP", "RECTANGLE", "Rectangle", false},
		{"TABLE", "RECTANGLE", "Rectangle", false}, {"TABLE_CELL", "RECTANGLE", "Rectangle", false},
		{"BRUSH", "RECTANGLE", "Rectangle", false}, {"BRUSH", "VECTOR", "Vector", true},
	}
	var ids []figcodec.ID
	patches := make(map[figcodec.ID]map[string]any)
	for _, tt := range tests {
		spec := figcodec.LayerSpec{Parent: page, Kind: tt.scene, Name: tt.wire + " " + tt.scene, Bounds: figcodec.Bounds{Width: 20, Height: 10}}
		if tt.path {
			spec.Vector = &figcodec.VectorNetwork{}
			if err := appendSVGPath(spec.Vector, "M 0 0 L 20 0 L 20 10 Z", "NONZERO", true, true); err != nil {
				t.Fatal(err)
			}
		}
		id, err := doc.AddLayer(ctx, spec)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
		patches[id] = map[string]any{"type": tt.wire}
		if tt.wire == "BRUSH" {
			patches[id]["brushType"] = "STRETCH"
		}
	}
	s.doc = openMutationFIG(t, queryMetadataFixture(t, writeMutationFIG(t, s), patches))
	for i, tt := range tests {
		id := ids[i]
		t.Run(tt.wire+"_"+tt.scene, func(t *testing.T) {
			inspect, err := s.tool("get_node", jsontext.Value(`{"id":"`+id.String()+`","depth":0}`))
			if err != nil {
				t.Fatal(err)
			}
			var info nativeNodeInfo
			if err = json.Unmarshal([]byte(inspect.Text), &info); err != nil || info.Kind != tt.scene {
				t.Fatalf("公开查询类型 %q，期望 %s: %v", info.Kind, tt.scene, err)
			}
			query, err := json.Marshal(map[string]string{"type": tt.scene, "name": tt.wire + " " + tt.scene})
			if err != nil {
				t.Fatal(err)
			}
			reply, err := s.tool("find_nodes", query)
			if err != nil {
				t.Fatal(err)
			}
			var search struct {
				Count int `json:"count"`
				Nodes []struct {
					ID   string `json:"id"`
					Type string `json:"type"`
				} `json:"nodes"`
			}
			if err = json.Unmarshal([]byte(reply.Text), &search); err != nil || search.Count != 1 || len(search.Nodes) != 1 || search.Nodes[0].ID != id.String() || search.Nodes[0].Type != tt.scene {
				t.Fatalf("搜索类型 %s: %s, %v", tt.scene, reply.Text, err)
			}
			jsx := readNativeJSXTest(t, s, id.String()).JSX
			if !strings.HasPrefix(jsx, "<"+tt.tag+" ") || tt.path && !strings.Contains(jsx, "paths={") {
				t.Fatalf("JSX 未保留 %s 的可见几何: %s", tt.scene, jsx)
			}
		})
	}
	saved := openMutationFIG(t, writeMutationFIG(t, s))
	for i, tt := range tests {
		if node, ok := saved.Node(ids[i]); !ok || node.Kind != tt.wire {
			t.Fatalf("保存后源类型 %q，期望 %q", node.Kind, tt.wire)
		}
	}
}
