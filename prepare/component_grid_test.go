package prepare

import (
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestPlacedLayoutGridsKeepSourceAndOverrideOwnership(t *testing.T) {
	id := func(local uint32) figcodec.ID { return figcodec.ID{Session: 1, Local: local} }
	guid := func(local uint32) map[string]any { return map[string]any{"sessionID": uint32(1), "localID": local} }
	node := func(local, parent uint32, kind, position string) map[string]any {
		n := map[string]any{
			"guid": guid(local), "type": kind, "phase": "CREATED",
			"size": map[string]any{"x": float32(20), "y": float32(20)},
		}
		if parent != 0 {
			n["parentIndex"] = map[string]any{"guid": guid(parent), "position": position}
		}
		return n
	}
	instance := func(local, parent, component uint32, pos string) map[string]any {
		n := node(local, parent, "INSTANCE", pos)
		n["symbolData"] = map[string]any{"symbolID": guid(component)}
		return n
	}
	clear := func(n map[string]any, target uint32) {
		n["symbolData"].(map[string]any)["symbolOverrides"] = []any{map[string]any{
			"guidPath":    map[string]any{"guids": []any{guid(target)}},
			"layoutGrids": []any{},
		}}
	}
	master := node(3, 2, "SYMBOL", "a")
	grids := []any{map[string]any{"axis": "X", "pattern": "GRID", "sectionSize": float32(5), "visible": true}}
	master["layoutGrids"] = grids
	outer := instance(7, 2, 5, "d")
	clear(outer, 4)
	self := instance(8, 2, 3, "e")
	self["layoutGrids"] = grids
	clear(self, 3)
	empty := instance(9, 2, 3, "f")
	empty["layoutGrids"] = []any{}
	doc := documentWithIdentityRecords(t, []any{
		node(1, 0, "DOCUMENT", ""), node(2, 1, "CANVAS", "a"), master, node(10, 3, "RECTANGLE", "a"),
		node(5, 2, "SYMBOL", "b"), instance(4, 5, 3, "a"),
		instance(6, 2, 3, "c"), outer, self, empty,
	})
	projected, _ := checkLargeProjectionParity(t, doc)
	for _, tc := range []struct {
		local     uint32
		effective int
		raw       int
	}{{3, 1, 1}, {4, 1, -1}, {6, 1, -1}, {8, 0, 1}, {9, 0, 0}} {
		layer := projected.nodes[id(tc.local)]
		g, ok := layer["layoutGrids"].([]any)
		if !ok || len(g) != tc.effective {
			t.Errorf("%s effective grid count %d, expected %d", id(tc.local), len(g), tc.effective)
		}
		src := layer["source"].(sourceRecord)
		if src.Format != "fig" || src.ID != id(tc.local).String() {
			t.Errorf("%s lost its archived identity", id(tc.local))
		}
		data, has := src.FIG.RawNodeFields["layoutGrids"].([]any)
		if has != (tc.raw >= 0) || has && len(data) != tc.raw {
			t.Errorf("%s archived grid count %d, present %t", id(tc.local), len(data), has)
		}
	}
	owner := projected.nodes[id(7)]
	kids, err := preparedChildIDs(owner)
	if err != nil || len(kids) != 1 {
		t.Fatal(kids, err)
	}
	placed := projected.nodes[kids[0]]
	if g, ok := placed["layoutGrids"].([]any); !ok || len(g) != 0 {
		t.Fatalf("nested clear lost: %v", placed["layoutGrids"])
	}
	if _, has := placed["source"].(sourceRecord).FIG.RawNodeFields["layoutGrids"]; has {
		t.Fatal("nested override was copied into generated source metadata")
	}
	for _, local := range []uint32{7, 8} {
		src := projected.nodes[id(local)]["source"].(sourceRecord)
		if len(src.FIG.SymbolOverrides) != 1 {
			t.Fatalf("owner %v lost its declaration", id(local))
		}
		clear, ok := src.FIG.SymbolOverrides[0].(map[string]any)["layoutGrids"].([]any)
		if !ok || len(clear) != 0 {
			t.Fatalf("owner %v lost its archived grid clear", id(local))
		}
	}
}

func TestMaterialTrailingIconClaimsAnEmptyGuideList(t *testing.T) {
	doc := openSceneFixture(t, "material3.fig")
	owner := figcodec.ID{Session: 54940, Local: 53877}
	geometry, err := doc.InstanceGeometry(t.Context(), owner)
	if err != nil {
		t.Fatal(err)
	}
	clear, ok := geometry.Overrides["52798:24680"].Presentation["layoutGrids"].([]any)
	if !ok || len(clear) != 0 {
		t.Fatal("the archived trailing icon override changed")
	}
	scene := projectFixtureOccurrences(t, doc, owner)
	claims := scene.nodes[owner]["instanceOverrides"].(map[string]any)["descendants"].(map[string]any)["entries"].([]preparedEntry)
	for _, target := range claims {
		id, err := figcodec.ParseID(target[0].(string))
		if err != nil {
			t.Fatal(err)
		}
		layer := scene.nodes[id]
		if layer["componentId"] != "51525:5210" {
			continue
		}
		for _, field := range target[1].(map[string]any)["entries"].([]preparedEntry) {
			if field[0] != "layoutGrids" {
				continue
			}
			clear, ok := field[1].([]any)
			if !ok || len(clear) != 0 {
				t.Fatalf("incorrect guide claim: %v", field[1])
			}
			raw := layer["source"].(sourceRecord)
			if raw.Format != nil || raw.ID != nil {
				t.Fatal("generated icon acquired independent provenance")
			}
			if _, exists := raw.FIG.RawNodeFields["layoutGrids"]; exists {
				t.Fatal("generated icon duplicated its owner's guide declaration")
			}
			return
		}
	}
	t.Fatal("the prepared owner lost its trailing icon guide claim")
}
