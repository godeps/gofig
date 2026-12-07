package canvas

import (
	"encoding/json/v2"
	"fmt"
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

type occurrenceExportFixture struct {
	session                 *nativeSession
	owner, physical, source figcodec.ID
	target, container       string
	hidden, sibling, effect string
	unclipped, ownRotation  string
	siblingContainer        string
}

func newOccurrenceExportFixture(t *testing.T) occurrenceExportFixture {
	t.Helper()
	ctx := t.Context()
	doc, err := figcodec.NewDocument(ctx, "Export")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	add := func(spec figcodec.LayerSpec) figcodec.ID {
		t.Helper()
		id, err := doc.AddLayer(ctx, spec)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	frame := func(parent figcodec.ID, name string, bounds figcodec.Bounds, clips bool) figcodec.ID {
		t.Helper()
		return add(figcodec.LayerSpec{Parent: parent, Kind: "FRAME", Name: name, Bounds: bounds, Clips: clips})
	}
	declare := func(id figcodec.ID, kind string, definition *figcodec.ID) {
		t.Helper()
		if err := doc.DeclareDesignContainer(ctx, id, kind, definition, false); err != nil {
			t.Fatal(err)
		}
	}
	red := figcodec.Color{R: 1, A: 1}
	blue := figcodec.Color{B: 1, A: 1}
	inner := frame(page, "Inner master", figcodec.Bounds{X: 420, Width: 60, Height: 40}, false)
	container := frame(inner, "Clip", figcodec.Bounds{X: 5, Y: 6, Width: 18, Height: 20}, true)
	source := add(figcodec.LayerSpec{
		Parent: container, Kind: "RECTANGLE", Name: "Target",
		Bounds: figcodec.Bounds{X: 2, Y: 3, Width: 20, Height: 8}, Solid: &red,
	})
	add(figcodec.LayerSpec{
		Parent: container, Kind: "RECTANGLE", Name: "Same-position distractor",
		Bounds: figcodec.Bounds{X: 2, Y: 3, Width: 5, Height: 8}, Solid: &blue,
	})
	hidden := add(figcodec.LayerSpec{
		Parent: container, Kind: "RECTANGLE", Name: "Hidden",
		Bounds: figcodec.Bounds{Width: 10, Height: 10}, Solid: &blue,
		Visual: figcodec.LayerVisual{Visible: new(false)},
	})
	effect := add(figcodec.LayerSpec{
		Parent: inner, Kind: "RECTANGLE", Name: "Stroke and shadow",
		Bounds: figcodec.Bounds{X: 38, Y: 18, Width: 8, Height: 6}, Solid: &red,
		Visual: figcodec.LayerVisual{
			Stroke:  &figcodec.LayerStroke{Weight: 2, Align: "OUTSIDE"},
			Strokes: []figcodec.LayerPaint{{Paint: figcodec.Paint{Kind: "SOLID", Color: blue, Opacity: 1, Visible: true}}},
			Effects: []figcodec.LayerEffect{{Effect: figcodec.Effect{Kind: "DROP_SHADOW", X: 4, Color: blue}, Visible: true}},
		},
	})
	declare(inner, "SYMBOL", nil)
	outer := frame(page, "Outer master", figcodec.Bounds{X: 500, Width: 80, Height: 60}, false)
	nested := frame(outer, "Nested placement", figcodec.Bounds{X: 11, Y: 7, Width: 60, Height: 40}, false)
	declare(nested, "INSTANCE", &inner)
	declare(outer, "SYMBOL", nil)
	physical := add(figcodec.LayerSpec{
		Parent: page, Kind: "RECTANGLE", Name: "Physical layer",
		Bounds: figcodec.Bounds{X: 154, Y: 79, Width: 10, Height: 23}, Solid: &blue,
	})
	stage := add(figcodec.LayerSpec{
		Parent: page, Kind: "FRAME", Name: "Rotated parent",
		Bounds: figcodec.Bounds{X: 100, Y: 50, Width: 100, Height: 100}, Clips: true,
		Visual: figcodec.LayerVisual{Rotation: 90},
	})
	owner := frame(stage, "Edited placement", figcodec.Bounds{X: 13, Y: 17, Width: 80, Height: 60}, false)
	declare(owner, "INSTANCE", &outer)
	sibling := frame(page, "Other placement", figcodec.Bounds{X: 300, Y: 20, Width: 80, Height: 60}, false)
	declare(sibling, "INSTANCE", &outer)
	plain := frame(page, "Unclipped master", figcodec.Bounds{X: 600, Width: 40, Height: 40}, false)
	plainChild := add(figcodec.LayerSpec{
		Parent: plain, Kind: "RECTANGLE", Name: "Unclipped target",
		Bounds: figcodec.Bounds{X: 6, Y: 7, Width: 20, Height: 8}, Solid: &red,
	})
	turnedChild := add(figcodec.LayerSpec{
		Parent: plain, Kind: "RECTANGLE", Name: "Target with own rotation",
		Bounds: figcodec.Bounds{X: 30, Y: 7, Width: 20, Height: 8}, Solid: &blue,
		Visual: figcodec.LayerVisual{Rotation: 90},
	})
	declare(plain, "SYMBOL", nil)
	plainInstance := frame(page, "Unclipped placement", figcodec.Bounds{X: 260, Y: 120, Width: 40, Height: 40}, false)
	declare(plainInstance, "INSTANCE", &plain)
	s := &nativeSession{ctx: ctx, doc: doc, page: page, spec: Spec{MaxSteps: 16}}
	placement := owner.String() + "/" + nested.String() + "/"
	other := sibling.String() + "/" + nested.String() + "/"
	return occurrenceExportFixture{
		session: s, owner: owner, physical: physical, source: source, target: placement + source.String(),
		container: placement + container.String(), hidden: placement + hidden.String(),
		sibling: other + source.String(), effect: placement + effect.String(),
		unclipped:        plainInstance.String() + "/" + plainChild.String(),
		ownRotation:      plainInstance.String() + "/" + turnedChild.String(),
		siblingContainer: other + container.String(),
	}
}

func TestNativeOccurrenceExportBounds(t *testing.T) {
	f := newOccurrenceExportFixture(t)
	s := f.session
	var info nativeNodeInfo
	reply, err := s.getNode([]byte(fmt.Sprintf(`{"id":%q,"depth":1}`, f.container)))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(reply.Text), &info); err != nil || len(info.Children) < 1 || info.Children[0].ID != f.target {
		t.Fatalf("get_node 未返回预期的后代路径: %+v / %v", info, err)
	}
	for _, sample := range []struct {
		name string
		ids  []string
		want figcodec.Bounds
	}{
		{"单选旋转裁切祖先中的后代", []string{info.Children[0].ID}, figcodec.Bounds{X: 2, Y: 3, Width: 20, Height: 8}},
		{"未裁切也未旋转的后代", []string{f.unclipped}, figcodec.Bounds{X: 6, Y: 7, Width: 20, Height: 8}},
		{"合并物理层和旋转实例后代", []string{f.target, f.physical.String(), f.target}, figcodec.Bounds{X: 154, Y: 79, Width: 33, Height: 23}},
		{"合并物理层和普通实例后代", []string{f.unclipped, f.physical.String()}, figcodec.Bounds{X: 154, Y: 79, Width: 132, Height: 56}},
		{"单选图层的描边及阴影", []string{f.effect}, figcodec.Bounds{X: 36, Y: 16, Width: 16, Height: 10}},
	} {
		t.Run(sample.name, func(t *testing.T) {
			selection, err := s.imageExportSelection(sample.ids)
			if err != nil {
				t.Fatal(err)
			}
			got, _, err := s.scopedExportBounds(selection)
			if err != nil || got.viewportBounds() != sample.want || len(selection.pending) != 0 {
				t.Fatalf("选区范围 = %+v, pending = %v, err = %v", got, selection.pending, err)
			}
		})
	}
	for _, path := range []string{f.hidden, f.target + "/9:9"} {
		args := fmt.Sprintf(`{"ids":[%q,%q]}`, f.owner.String(), path)
		if _, err := s.exportImage([]byte(args)); err == nil || !strings.Contains(err.Error(), "was not found or is hidden") {
			t.Fatalf("隐藏或未知路径 %q 返回 %v", path, err)
		}
	}
	s.spec.SelectionIDs, s.selection = []string{f.owner.String()}, []figcodec.ID{f.owner}
	if _, err := s.imageExportSelection([]string{f.sibling}); err == nil {
		t.Fatal("接受了选区外的实例路径")
	}
	if _, err := s.imageExportSelection([]string{f.physical.String(), f.target}); err != nil {
		t.Fatalf("同页物理图层与选区内实例后代应可混合导出: %v", err)
	}
	runMutation(t, s, "update_node", fmt.Sprintf(`{"id":%q,"visible":false}`, f.container))
	args := fmt.Sprintf(`{"ids":[%q,%q]}`, f.physical.String(), f.target)
	if _, err := s.exportImage([]byte(args)); err == nil || !strings.Contains(err.Error(), "was not found or is hidden") {
		t.Fatalf("被祖先隐藏的实例后代返回 %v", err)
	}
}
