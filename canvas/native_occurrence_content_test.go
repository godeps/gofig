package canvas

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"reflect"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestNativeOccurrenceRenameAndVisibilityStayWithinSelection(t *testing.T) {
	ctx := t.Context()
	doc, err := figcodec.NewDocument(ctx, "实例")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	add := func(parent figcodec.ID, kind, name string) figcodec.ID {
		t.Helper()
		id, err := doc.AddLayer(ctx, figcodec.LayerSpec{
			Parent: parent, Kind: kind, Name: name,
			Bounds: figcodec.Bounds{Width: 60, Height: 20},
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	master := add(page, "FRAME", "主组件")
	shape := add(master, "RECTANGLE", "原名")
	if err := doc.DeclareDesignContainer(ctx, master, "SYMBOL", nil, true); err != nil {
		t.Fatal(err)
	}
	place := func(name string) figcodec.ID {
		t.Helper()
		id := add(page, "FRAME", name)
		if err := doc.DeclareDesignContainer(ctx, id, "INSTANCE", &master, false); err != nil {
			t.Fatal(err)
		}
		return id
	}
	owner, sibling := place("选区"), place("兄弟")
	s := &nativeSession{
		ctx: ctx, doc: doc, page: page, selection: []figcodec.ID{owner},
		spec: Spec{SelectionIDs: []string{owner.String()}, MaxSteps: 4},
	}
	before := make(map[figcodec.ID]map[string][32]byte)
	for _, id := range []figcodec.ID{shape, master, sibling} {
		before[id] = componentRecordFields(t, doc, id.String())
	}
	path := owner.String() + "/" + shape.String()
	for _, outside := range []string{shape.String(), sibling.String() + "/" + shape.String()} {
		r, err := s.Do(Command{
			Action: "tool", Name: "update_node",
			Args: jsontext.Value(fmt.Sprintf(`{"id":%q,"name":"越权","visible":false}`, outside)),
		})
		if err != nil || r.Error == "" || s.revision != 0 {
			t.Fatalf("接受越权覆盖 %s: %+v / %v", outside, r, err)
		}
	}
	r, err := s.Do(Command{
		Action: "tool", Name: "update_node",
		Args: jsontext.Value(fmt.Sprintf(`{"id":%q,"name":"已重命名","visible":false}`, path)),
	})
	if err != nil || r.Error != "" || s.revision != 1 {
		t.Fatalf("更新实例后代失败: %+v / %v", r, err)
	}
	var raw bytes.Buffer
	if err := doc.Write(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	s.doc = openPaletteFixture(t, raw.Bytes())
	r, err = s.Do(Command{Action: "tool", Name: "get_node", Args: jsontext.Value(fmt.Sprintf(`{"id":%q}`, path))})
	var node map[string]any
	if err != nil || r.Error != "" || json.Unmarshal([]byte(r.Text), &node) != nil ||
		node["id"] != path || node["name"] != "已重命名" || node["visible"] != false {
		t.Fatalf("实例后代重开后缺少覆盖: %+v / %v", r, err)
	}
	for id, fields := range before {
		if !reflect.DeepEqual(fields, componentRecordFields(t, s.doc, id.String())) {
			t.Fatalf("覆盖改写了源图层或兄弟放置 %s", id)
		}
	}
}
