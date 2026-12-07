package codec

import (
	"bytes"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/godeps/gofig/codec/kiwi"
)

func occurrenceTestLayer(t *testing.T, d *Document, parent ID, kind string, width, height, x, y float32, patch map[string]any) ID {
	t.Helper()
	id, err := d.allocateID()
	if err != nil {
		t.Fatal(err)
	}
	node := Node{ID: id, Parent: parent, HasParent: true, Kind: kind, Visible: true, Opacity: 1,
		Position: nextPosition(d, d.nodes[parent]), HasSize: true, Width: width, Height: height, Transform: [6]float32{1, 0, x, 0, 1, y}}
	fields := rootFields(node)
	fields["parentIndex"], fields["size"], fields["transform"] = encodeParent(parent, node.Position), map[string]any{"x": width, "y": height}, encodeMatrix(node.Transform)
	for key, value := range patch {
		fields[key] = value
	}
	if err := d.appendNode(t.Context(), &node, fields); err != nil {
		t.Fatal(err)
	}
	d.nodes[parent].Children = append(d.nodes[parent].Children, id)
	return id
}

func occurrenceTestPath(ids ...ID) map[string]any {
	path := make([]any, len(ids))
	for i, id := range ids {
		path[i] = encodeID(id)
	}
	return map[string]any{"guids": path}
}

func reopenOccurrenceTest(t *testing.T, d *Document) *Document {
	t.Helper()
	var saved bytes.Buffer
	if err := d.Write(t.Context(), &saved); err != nil {
		t.Fatal(err)
	}
	archive, err := OpenArchive(bytes.NewReader(saved.Bytes()), int64(saved.Len()))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := OpenDocument(t.Context(), archive)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestWalkInstanceSeparatesMissingDependencyFromUnsupportedDerivedFields(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "主组件诊断")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	symbol := occurrenceTestLayer(t, doc, page, "SYMBOL", 10, 10, 0, 0, nil)
	missing := ID{Session: 4, Local: 2}
	addInstance := func(target ID) ID {
		return occurrenceTestLayer(t, doc, page, "INSTANCE", 10, 10, 0, 0, map[string]any{
			"symbolData": map[string]any{"symbolID": encodeID(target)},
			"derivedSymbolData": []any{
				map[string]any{"guidPath": occurrenceTestPath(target), "locked": true},
			},
		})
	}
	missingInstance, unsupportedInstance := addInstance(missing), addInstance(symbol)
	doc = reopenOccurrenceTest(t, doc)
	visit := func(_ InstanceOccurrence, _ func() error) error {
		t.Fatal("无有效外观时进入了实例绘制")
		return nil
	}
	root, err := doc.InstanceRoot(ctx, missingInstance)
	if err != nil || root.Layer.MainSymbol != missing || root.Definition != (ID{}) || len(root.Edits) != 0 {
		t.Fatalf("缺主件时根缓存不参与展示: %+v / %v", root, err)
	}
	err = doc.CheckInstanceDependency(ctx, missingInstance)
	dependency, ok := errors.AsType[*MissingComponentError](err)
	if !ok || dependency.Instance != missingInstance || dependency.Target != missing || dependency.Unwrap() != nil ||
		len(dependency.Source.Derived) != 1 || !slices.Contains(dependency.Source.Derived[0].Fields, "locked") {
		t.Fatalf("未支持的派生属性掩盖了缺失依赖或其原始证据: %v", err)
	}
	err = doc.WalkInstance(ctx, unsupportedInstance, visit)
	if _, missing := errors.AsType[*MissingComponentError](err); err == nil || missing || !strings.Contains(err.Error(), "锁定覆盖") {
		t.Fatalf("存在主组件时应报告实际的派生属性限制: %v", err)
	}
}

func TestScaledOccurrenceKeepsPresentationCacheAndChecksVisibleDifferences(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "缩放实例")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	master := occurrenceTestLayer(t, doc, page, "SYMBOL", 20, 20, 0, 0, nil)
	box := occurrenceTestLayer(t, doc, master, "FRAME", 16, 16, 2, 2, map[string]any{
		"strokeWeight": float32(2), "cornerRadius": float32(4), "stackMode": "HORIZONTAL",
		"stackPrimarySizing": "FIXED", "stackSpacing": float32(6),
	})
	boxEdit := map[string]any{"guidPath": occurrenceTestPath(box), "cornerRadius": float32(5)}
	boxCache := map[string]any{
		"guidPath": occurrenceTestPath(box), "cornerRadius": float32(99), "strokeWeight": float32(4),
		"stackSpacing": float32(12), "borderTopWeight": float32(88), "rectangleTopLeftCornerRadius": float32(66),
	}
	nested := func(gap float32) ID {
		cache := make(map[string]any, len(boxCache))
		for field, value := range boxCache {
			cache[field] = value
		}
		cache["stackSpacing"] = gap
		assembly := occurrenceTestLayer(t, doc, page, "SYMBOL", 40, 40, 0, 0, nil)
		placed := occurrenceTestLayer(t, doc, assembly, "INSTANCE", 40, 40, 0, 0, map[string]any{
			"symbolData":        map[string]any{"symbolID": encodeID(master), "uniformScaleFactor": float32(2), "symbolOverrides": []any{boxEdit}},
			"derivedSymbolData": []any{cache},
		})
		return occurrenceTestLayer(t, doc, page, "INSTANCE", 20, 20, 0, 0, map[string]any{
			"symbolData":        map[string]any{"symbolID": encodeID(assembly), "uniformScaleFactor": float32(.5)},
			"derivedSymbolData": []any{map[string]any{"guidPath": occurrenceTestPath(placed, box), "strokeWeight": float32(2)}},
		})
	}
	good, different := nested(12), nested(13)
	doc = reopenOccurrenceTest(t, doc)
	for _, root := range []ID{good, different} {
		matched := false
		err := doc.WalkInstance(ctx, root, func(o InstanceOccurrence, children func() error) error {
			if o.Layer.ID != box {
				return children()
			}
			matched = true
			if o.Layer.Radius != 5 || o.Layer.StrokeWeight != 2 || o.Layer.Stack.Gap != 6 || o.Layer.Width != 16 ||
				o.Edits[1].CachedPresentation["cornerRadius"] != float32(99) || o.Edits[1].CachedPresentation["borderTopWeight"] != float32(88) {
				t.Fatalf("外层比例、显式圆角或派生原字段有误: %+v", o.Layer)
			}
			return o.CheckDerivedPresentation(ctx, doc, true)
		})
		if !matched || root == good && err != nil || root == different && (err == nil || !strings.Contains(err.Error(), `"stackSpacing"`)) {
			t.Fatalf("冗余缓存或真实布局差异未正确处理: %s / %v", root, err)
		}
	}
}

func TestInstanceOccurrencesRepeatedMasters(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "组件")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	master := occurrenceTestLayer(t, doc, page, "SYMBOL", 20, 20, 0, 0, nil)
	alternate := occurrenceTestLayer(t, doc, page, "SYMBOL", 20, 20, 0, 0, nil)
	shapeKey := ID{Session: 99, Local: 1}
	shape := occurrenceTestLayer(t, doc, master, "RECTANGLE", 5, 4, 2, 3, map[string]any{"overrideKey": encodeID(shapeKey)})
	otherShape := occurrenceTestLayer(t, doc, alternate, "ELLIPSE", 6, 5, 3, 4, nil)
	outer := occurrenceTestLayer(t, doc, page, "SYMBOL", 60, 20, 0, 0, nil)
	group := occurrenceTestLayer(t, doc, outer, "GROUP", 60, 20, 0, 0, nil)
	leftKey := ID{Session: 99, Local: 2}
	left := occurrenceTestLayer(t, doc, group, "INSTANCE", 20, 20, 0, 0, map[string]any{
		"overrideKey": encodeID(leftKey),
		"symbolData": map[string]any{"symbolID": encodeID(master), "symbolOverrides": []any{
			map[string]any{"guidPath": occurrenceTestPath(shapeKey), "visible": false},
		}},
	})
	right := occurrenceTestLayer(t, doc, group, "INSTANCE", 20, 20, 20, 0, map[string]any{
		"symbolData": map[string]any{"symbolID": encodeID(master)},
	})
	swap := occurrenceTestLayer(t, doc, group, "INSTANCE", 20, 20, 40, 0, map[string]any{
		"symbolData": map[string]any{"symbolID": encodeID(master), "symbolOverrides": []any{
			map[string]any{"guidPath": occurrenceTestPath(shapeKey), "visible": false},
		}},
	})
	transform := [6]float32{0, -1, 70, 1, 0, 10}
	placed := occurrenceTestLayer(t, doc, page, "INSTANCE", 120, 40, 0, 0, map[string]any{
		"transform": encodeMatrix(transform),
		"symbolData": map[string]any{"symbolID": encodeID(outer), "uniformScaleFactor": float32(2), "symbolOverrides": []any{
			map[string]any{"guidPath": occurrenceTestPath(outer), "size": map[string]any{"x": float32(60), "y": float32(20)}},
			map[string]any{"guidPath": occurrenceTestPath(leftKey, shapeKey), "visible": true},
			map[string]any{"guidPath": occurrenceTestPath(right, shapeKey), "visible": false, "size": map[string]any{"x": float32(7), "y": float32(8)}},
			map[string]any{"guidPath": occurrenceTestPath(swap), "overriddenSymbolID": encodeID(alternate)},
		}},
		"derivedSymbolData": []any{
			map[string]any{"guidPath": occurrenceTestPath(leftKey, shapeKey), "size": map[string]any{"x": float32(9), "y": float32(11)},
				"transform": encodeMatrix([6]float32{1, 0, 1, 0, 1, 2})},
			map[string]any{"guidPath": occurrenceTestPath(swap, otherShape), "transform": encodeMatrix([6]float32{1, 0, 6, 0, 1, 9})},
		},
	})
	check := func(d *Document, rootTransform [6]float32) {
		t.Helper()
		got := make(map[string]InstanceOccurrence)
		if err := d.WalkInstance(ctx, placed, func(layer InstanceOccurrence, children func() error) error {
			if _, duplicate := got[layer.Path]; duplicate {
				t.Fatalf("放置路径重复 %s", layer.Path)
			}
			got[layer.Path] = layer
			return children()
		}); err != nil {
			t.Fatal(err)
		}
		find := func(ids ...ID) InstanceOccurrence {
			t.Helper()
			key := InstancePathKey(append([]ID{placed}, ids...))
			layer, ok := got[key]
			if !ok {
				t.Fatalf("缺少放置 %s", key)
			}
			return layer
		}
		r := find()
		l, sibling, replacement := find(left, shape).Layer, find(right, shape).Layer, find(swap, otherShape).Layer
		if r.Scale != 2 || r.Layer.Transform != rootTransform || r.Layer.Width != 120 || r.Layer.Height != 40 ||
			l.ID != shape || !l.Visible || l.Width != 9 || l.Height != 11 || l.Transform[2] != 1 || l.Transform[5] != 2 ||
			sibling.ID != shape || sibling.Visible || sibling.Width != 14 || sibling.Height != 16 || sibling.Transform[2] != 4 ||
			find(right).Layer.Transform[2] != 40 || find(swap).Definition != alternate || replacement.Transform[2] != 6 || replacement.Transform[5] != 9 {
			t.Fatalf("放置尺寸、替换或兄弟实例覆盖错位: %+v / %+v / %+v / %+v", r.Layer, l, sibling, replacement)
		}
	}
	doc = reopenOccurrenceTest(t, doc)
	check(doc, transform)
	original := bytes.Clone(doc.records[doc.nodes[shape].recordIndex])
	transform[2] = 77
	if err := doc.SetGeometry(ctx, placed, GeometryChange{X: &transform[2]}); err != nil {
		t.Fatal(err)
	}
	doc = reopenOccurrenceTest(t, doc)
	check(doc, transform)
	if !bytes.Equal(original, doc.records[doc.nodes[shape].recordIndex]) {
		t.Fatal("编辑实例改写了共享源图层")
	}
}

func TestInstanceOccurrenceGraphErrors(t *testing.T) {
	ctx := t.Context()
	t.Run("cycle", func(t *testing.T) {
		doc, err := NewDocument(ctx, "循环")
		if err != nil {
			t.Fatal(err)
		}
		page := doc.Pages()[0]
		master := occurrenceTestLayer(t, doc, page, "SYMBOL", 20, 20, 0, 0, nil)
		instance := map[string]any{"symbolData": map[string]any{"symbolID": encodeID(master)}, "visible": false}
		occurrenceTestLayer(t, doc, master, "INSTANCE", 20, 20, 0, 0, instance)
		root := occurrenceTestLayer(t, doc, page, "INSTANCE", 20, 20, 0, 0, instance)
		err = reopenOccurrenceTest(t, doc).WalkInstance(ctx, root, func(_ InstanceOccurrence, children func() error) error { return children() })
		if err == nil || !strings.Contains(err.Error(), "形成环") {
			t.Fatalf("组件循环未被拒绝: %v", err)
		}
	})
	t.Run("ambiguous", func(t *testing.T) {
		doc, err := NewDocument(ctx, "多义路径")
		if err != nil {
			t.Fatal(err)
		}
		page := doc.Pages()[0]
		master := occurrenceTestLayer(t, doc, page, "SYMBOL", 20, 20, 0, 0, nil)
		key := ID{Session: 99, Local: 1}
		for range 2 {
			occurrenceTestLayer(t, doc, master, "RECTANGLE", 10, 10, 0, 0, map[string]any{"overrideKey": encodeID(key)})
		}
		root := occurrenceTestLayer(t, doc, page, "INSTANCE", 20, 20, 0, 0, map[string]any{
			"symbolData": map[string]any{"symbolID": encodeID(master), "symbolOverrides": []any{
				map[string]any{"guidPath": occurrenceTestPath(key), "visible": false},
			}},
		})
		err = reopenOccurrenceTest(t, doc).WalkInstance(ctx, root, func(_ InstanceOccurrence, children func() error) error { return children() })
		if err == nil || !strings.Contains(err.Error(), "同时匹配") {
			t.Fatalf("多义的组件路径未被拒绝: %v", err)
		}
	})
	t.Run("depth", func(t *testing.T) {
		doc, err := NewDocument(ctx, "深层放置")
		if err != nil {
			t.Fatal(err)
		}
		page := doc.Pages()[0]
		master := occurrenceTestLayer(t, doc, page, "SYMBOL", 20, 20, 0, 0, nil)
		for range 256 {
			next := occurrenceTestLayer(t, doc, page, "SYMBOL", 20, 20, 0, 0, nil)
			occurrenceTestLayer(t, doc, next, "INSTANCE", 20, 20, 0, 0, map[string]any{"symbolData": map[string]any{"symbolID": encodeID(master)}})
			master = next
		}
		root := occurrenceTestLayer(t, doc, page, "INSTANCE", 20, 20, 0, 0, map[string]any{"symbolData": map[string]any{"symbolID": encodeID(master)}})
		err = reopenOccurrenceTest(t, doc).WalkInstance(ctx, root, func(_ InstanceOccurrence, children func() error) error { return children() })
		if !errors.Is(err, kiwi.ErrLimit) {
			t.Fatalf("组件深度未受到限制: %v", err)
		}
	})
}

func TestOccurrencePropertyPrecedenceAndSourceRoundTrip(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "组件属性")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	labelProp, visibleProp := ID{Session: 9, Local: 1}, ID{Session: 9, Local: 2}
	label := func(text string) map[string]any {
		return map[string]any{"textValue": map[string]any{"characters": text}}
	}
	def := func(id ID, name, kind string, value map[string]any) map[string]any {
		return map[string]any{"id": encodeID(id), "name": name, "type": kind, "initialValue": value}
	}
	assign := func(id ID, value map[string]any) map[string]any {
		return map[string]any{"defID": encodeID(id), "value": value}
	}
	ref := func(id ID, field string) map[string]any {
		return map[string]any{"entries": []any{map[string]any{
			"variableField": field, "variableData": map[string]any{"dataType": "PROP_REF",
				"value": map[string]any{"propRefValue": map[string]any{"defId": encodeID(id)}}},
		}}}
	}
	set := occurrenceTestLayer(t, doc, page, "FRAME", 90, 20, 0, 0, map[string]any{
		"isStateGroup":      true,
		"componentPropDefs": []any{def(visibleProp, "Visible", "BOOL", map[string]any{"boolValue": false})},
	})
	master := occurrenceTestLayer(t, doc, set, "SYMBOL", 90, 20, 0, 0, map[string]any{
		"componentPropDefs": []any{def(labelProp, "Label", "TEXT", label("Default"))},
	})
	text := occurrenceTestLayer(t, doc, master, "TEXT", 90, 20, 0, 0, map[string]any{
		"textData":                map[string]any{"characters": "Saved"},
		"parameterConsumptionMap": ref(labelProp, "TEXT_DATA"),
	})
	shape := occurrenceTestLayer(t, doc, master, "RECTANGLE", 10, 10, 0, 0, map[string]any{
		"parameterConsumptionMap": ref(visibleProp, "VISIBLE"),
	})
	setDefault := occurrenceTestLayer(t, doc, page, "INSTANCE", 90, 20, 0, 0, map[string]any{
		"symbolData": map[string]any{"symbolID": encodeID(master)},
	})
	outer := occurrenceTestLayer(t, doc, page, "SYMBOL", 180, 20, 0, 0, nil)
	left := occurrenceTestLayer(t, doc, outer, "INSTANCE", 90, 20, 0, 0, map[string]any{
		"symbolData": map[string]any{"symbolID": encodeID(master), "symbolOverrides": []any{
			map[string]any{"guidPath": occurrenceTestPath(shape), "visible": false},
			map[string]any{"guidPath": occurrenceTestPath(text), "textData": map[string]any{"characters": "Inner explicit"}},
		}},
		"componentPropAssignments": []any{assign(labelProp, label("Local"))},
	})
	right := occurrenceTestLayer(t, doc, outer, "INSTANCE", 90, 20, 90, 0, map[string]any{
		"symbolData":               map[string]any{"symbolID": encodeID(master)},
		"componentPropAssignments": []any{assign(labelProp, label("Sibling"))},
	})
	placed := occurrenceTestLayer(t, doc, page, "INSTANCE", 180, 20, 0, 0, map[string]any{
		"symbolData": map[string]any{"symbolID": encodeID(outer), "symbolOverrides": []any{
			map[string]any{"guidPath": occurrenceTestPath(left), "componentPropAssignments": []any{
				assign(labelProp, label("Outer")), assign(visibleProp, map[string]any{"boolValue": true}),
			}},
		}},
	})
	layers := func(doc *Document, root ID) map[string]InstanceOccurrence {
		t.Helper()
		got := make(map[string]InstanceOccurrence)
		if err := doc.WalkInstance(ctx, root, func(o InstanceOccurrence, children func() error) error {
			got[o.Path] = o
			return children()
		}); err != nil {
			t.Fatal(err)
		}
		return got
	}
	doc = reopenOccurrenceTest(t, doc)
	got := layers(doc, placed)
	key := func(ids ...ID) string { return placed.String() + "/" + InstancePathKey(ids) }
	if got[key(left, text)].Layer.Text != "Outer" || !got[key(left, text)].TextChanged ||
		!got[key(left, shape)].Layer.Visible || got[key(right, text)].Layer.Text != "Sibling" || got[key(right, shape)].Layer.Visible {
		t.Fatalf("实例赋值优先级或兄弟作用域错误: %q / %q", got[key(left, text)].Layer.Text, got[key(right, text)].Layer.Text)
	}
	for id, want := range map[ID]map[string]string{
		left:  {labelProp.String(): "Outer", visibleProp.String(): "true"},
		right: {labelProp.String(): "Sibling"},
	} {
		layer := got[key(id)]
		props := make(map[string]any)
		if err := doc.QueryComponentProperties(ctx, *doc.nodes[id], props, layer.Edits...); err != nil {
			t.Fatal(err)
		}
		assignments, _ := props["componentPropertyAssignments"].(map[string]string)
		if !maps.Equal(assignments, want) {
			t.Errorf("实例 %s 的公开赋值 %v，期望 %v", id, assignments, want)
		}
	}
	got = layers(doc, setDefault)
	if got[setDefault.String()+"/"+text.String()].Layer.Text != "Default" ||
		got[setDefault.String()+"/"+shape.String()].Layer.Visible {
		t.Fatal("主组件文字或组件集布尔默认值未生效")
	}
	if err := doc.SetComponentProperty(ctx, setDefault, labelProp, "Saved"); err != nil {
		t.Fatal(err)
	}
	if layers(doc, setDefault)[setDefault.String()+"/"+text.String()].TextChanged {
		t.Fatal("字符与源相同时应保留源稿字形")
	}
	if err := doc.SetComponentProperty(ctx, setDefault, labelProp, "Edited"); err != nil {
		t.Fatal(err)
	}
	if err := doc.SetComponentProperty(ctx, setDefault, visibleProp, true); err != nil {
		t.Fatal(err)
	}
	doc = reopenOccurrenceTest(t, doc)
	got = layers(doc, setDefault)
	if got[setDefault.String()+"/"+text.String()].Layer.Text != "Edited" ||
		!got[setDefault.String()+"/"+shape.String()].Layer.Visible || doc.nodes[text].Text != "Saved" || !doc.nodes[shape].Visible {
		t.Fatal("保存重开后的属性值或源图层有误")
	}
	if got := layers(doc, placed); got[key(right, text)].Layer.Text != "Sibling" || got[key(right, shape)].Layer.Visible {
		t.Fatal("保存编辑改变了另一个放置")
	}
}

func TestOccurrencePropertyNativeGuards(t *testing.T) {
	for _, test := range []struct {
		name, kind, field string
		value             ComponentPropertyValue
	}{
		{name: "非容器插槽", kind: "RECTANGLE", field: "SLOT_CONTENT_ID", value: ComponentPropertyValue{Slot: true}},
		{name: "共享填充", kind: "RECTANGLE", field: "INHERIT_FILL_STYLE_ID"},
		{name: "分段文字", kind: "TEXT", field: "TEXT_DATA", value: ComponentPropertyValue{
			Text: new("Styled"), TextData: map[string]any{"characterStyleIDs": []any{uint32(0), uint32(1)}},
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ref := ComponentPropertyReference{ID: ID{Session: 1, Local: 6}, Field: test.field}
			err := ref.CheckNative(test.kind)
			if err == nil {
				err = ref.CheckNativeValue(test.value)
			}
			if err == nil {
				t.Fatalf("原生属性静默接收了%s", test.name)
			}
		})
	}
}

func TestOccurrenceRelativeGeometryDifferential(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "放置空间")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	master := occurrenceTestLayer(t, doc, page, "SYMBOL", 100, 60, 0, 0, nil)
	child := occurrenceTestLayer(t, doc, master, "RECTANGLE", 20, 10, 10, 15, map[string]any{
		"horizontalConstraint": "SCALE", "verticalConstraint": "MAX",
	})
	peer := occurrenceTestLayer(t, doc, master, "RECTANGLE", 30, 10, 40, 15, map[string]any{
		"horizontalConstraint": "STRETCH", "verticalConstraint": "CENTER",
	})
	root := occurrenceTestLayer(t, doc, page, "INSTANCE", 250, 140, 0, 0, map[string]any{
		"symbolData": map[string]any{"symbolID": encodeID(master), "uniformScaleFactor": float32(2), "symbolOverrides": []any{
			map[string]any{"guidPath": occurrenceTestPath(child), "size": map[string]any{"x": float32(24), "y": float32(12)},
				"transform": encodeMatrix([6]float32{0, -1, 12, 1, 0, 15}), "cornerRadius": float32(3), "strokeWeight": float32(2)},
		}},
		"derivedSymbolData": []any{
			map[string]any{"guidPath": occurrenceTestPath(peer), "transform": encodeMatrix([6]float32{1, 0, 84, 0, 1, 41})},
		},
	})
	doc = reopenOccurrenceTest(t, doc)
	got := make(map[ID]Node)
	if err := doc.WalkInstance(ctx, root, func(o InstanceOccurrence, children func() error) error {
		got[o.Layer.ID] = o.Layer
		return children()
	}); err != nil {
		t.Fatal(err)
	}
	// TS resizeFreeformOccurrence 先缩放作者尺寸和局部坐标，再叠加派生记录。
	if n := got[child]; n.Width != 60 || n.Height != 24 || n.Transform != ([6]float32{0, -1, 30, 1, 0, 50}) ||
		n.Radius != 6 || n.StrokeWeight != 4 {
		t.Fatalf("作者覆盖未正确转换到放置空间: %+v", n)
	}
	if n := got[peer]; n.Width != 110 || n.Height != 20 || n.Transform[2] != 84 || n.Transform[5] != 41 {
		t.Fatalf("派生位移丢失了未覆盖的自由约束尺寸: %+v", n)
	}
}

func TestOccurrenceSparseLayoutSnapshot(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "布局差量")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	master := occurrenceTestLayer(t, doc, page, "SYMBOL", 40, 20, 0, 0, map[string]any{
		"stackMode": "HORIZONTAL", "stackPrimarySizing": "FIXED", "stackVerticalPadding": float32(3),
	})
	first := occurrenceTestLayer(t, doc, master, "RECTANGLE", 12, 10, 4, 3, nil)
	second := occurrenceTestLayer(t, doc, master, "RECTANGLE", 14, 10, 18, 3, nil)
	floating := occurrenceTestLayer(t, doc, master, "RECTANGLE", 5, 5, 30, 4, map[string]any{
		"stackPositioning": "ABSOLUTE", "horizontalConstraint": "MAX",
	})
	makeRoot := func(version int32) ID {
		return occurrenceTestLayer(t, doc, page, "INSTANCE", 80, 20, 0, 0, map[string]any{
			"stackMode": "HORIZONTAL",
			"symbolData": map[string]any{"symbolID": encodeID(master), "symbolOverrides": []any{
				map[string]any{"guidPath": occurrenceTestPath(master), "stackSpacing": float32(6)},
			}},
			"derivedSymbolDataLayoutVersion": version,
			"derivedSymbolData": []any{
				map[string]any{"guidPath": occurrenceTestPath(first), "size": map[string]any{"x": float32(56), "y": float32(10)}},
				map[string]any{"guidPath": occurrenceTestPath(second), "transform": encodeMatrix([6]float32{1, 0, 66, 0, 1, 3})},
			},
		})
	}
	known, unknown := makeRoot(1), makeRoot(2)
	doc = reopenOccurrenceTest(t, doc)
	got := make(map[ID]Node)
	walk := func(o InstanceOccurrence, children func() error) error {
		got[o.Layer.ID] = o.Layer
		return children()
	}
	if err := doc.WalkInstance(ctx, known, walk); err != nil {
		t.Fatal(err)
	}
	if got[known].Stack.Padding[0] != 3 || got[known].Stack.Gap != 6 || got[first].Width != 56 ||
		got[first].Transform[2] != 4 || got[second].Width != 14 || got[second].Transform[2] != 66 || got[floating].Transform[2] != 70 {
		t.Fatalf("稀疏布局缓存覆盖了未声明的坐标、尺寸或内边距: %+v", got)
	}
	if err := doc.WalkInstance(ctx, unknown, walk); err == nil || !strings.Contains(err.Error(), "重新计算自动布局") {
		t.Fatalf("未知缓存版本应提示缺少布局依据: %v", err)
	}
	if _, err := doc.SetInstanceChildGeometry(ctx, known.String()+"/"+second.String(), GeometryChange{X: new(float32(12))}); err == nil {
		t.Fatal("流内子项的编辑需要重排")
	}
	path := known.String() + "/" + floating.String()
	if _, err := doc.SetInstanceChildGeometry(ctx, path, GeometryChange{X: new(float32(58)), Width: new(float32(8))}); err != nil {
		t.Fatal(err)
	}
	doc = reopenOccurrenceTest(t, doc)
	if err := doc.WalkInstance(ctx, known, walk); err != nil {
		t.Fatal(err)
	}
	source, _ := doc.Node(floating)
	if got[floating].Transform[2] != 58 || got[floating].Width != 8 ||
		got[second].Transform[2] != 66 || source.Transform[2] != 30 || source.Width != 5 {
		t.Fatalf("编辑影响了兄弟放置或原稿: %+v / %+v", got[floating], source)
	}
}

func TestOccurrenceReplacementKeepsMatchingLocalOverrides(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "替换后的实例")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	base := occurrenceTestLayer(t, doc, page, "SYMBOL", 30, 20, 0, 0, nil)
	old := occurrenceTestLayer(t, doc, page, "SYMBOL", 30, 20, 0, 0, nil)
	next := occurrenceTestLayer(t, doc, page, "SYMBOL", 30, 20, 0, 0, nil)
	sharedKey := ID{Session: 9, Local: 10}
	fields := map[string]any{"overrideKey": encodeID(sharedKey)}
	oldShape := occurrenceTestLayer(t, doc, old, "RECTANGLE", 10, 10, 0, 0, fields)
	retired := occurrenceTestLayer(t, doc, old, "RECTANGLE", 10, 10, 10, 0, nil)
	shape := occurrenceTestLayer(t, doc, next, "RECTANGLE", 10, 10, 3, 0, fields)
	outer := occurrenceTestLayer(t, doc, page, "SYMBOL", 60, 20, 0, 0, nil)
	local := occurrenceTestLayer(t, doc, outer, "INSTANCE", 30, 20, 0, 0, map[string]any{
		"symbolData": map[string]any{"symbolID": encodeID(base), "symbolOverrides": []any{
			map[string]any{"guidPath": occurrenceTestPath(base), "overriddenSymbolID": encodeID(old)},
			map[string]any{"guidPath": occurrenceTestPath(sharedKey), "opacity": float32(.5)},
			map[string]any{"guidPath": occurrenceTestPath(retired), "opacity": float32(.75)},
		}},
	})
	placed := occurrenceTestLayer(t, doc, page, "INSTANCE", 60, 20, 0, 0, map[string]any{
		"symbolData": map[string]any{"symbolID": encodeID(outer), "symbolOverrides": []any{
			map[string]any{"guidPath": occurrenceTestPath(local), "overriddenSymbolID": encodeID(next)},
		}},
	})
	ownSwap := occurrenceTestLayer(t, doc, page, "INSTANCE", 60, 20, 0, 0, map[string]any{
		"symbolData": map[string]any{"symbolID": encodeID(outer), "symbolOverrides": []any{
			map[string]any{"guidPath": occurrenceTestPath(local, sharedKey), "opacity": float32(.25)},
		}},
	})
	doc = reopenOccurrenceTest(t, doc)
	var inherited bool
	err = doc.WalkInstance(ctx, ownSwap, func(o InstanceOccurrence, children func() error) error {
		if o.Layer.ID == oldShape {
			inherited = true
			if o.Layer.Opacity != .25 {
				t.Fatalf("外层覆盖未定位到实例自己选择的主组件: %s / %g", o.Path, o.Layer.Opacity)
			}
		}
		return children()
	})
	if err != nil || !inherited {
		t.Fatalf("无法访问实例自己选择的主组件: %v", err)
	}
	path := InstancePathKey([]ID{placed, local, shape})
	check := func(doc *Document, x float32) {
		t.Helper()
		var matched bool
		err := doc.WalkInstance(ctx, placed, func(o InstanceOccurrence, children func() error) error {
			if o.Path == path {
				matched = true
				if o.Layer.Opacity != .5 || o.Layer.Transform[2] != x {
					t.Fatalf("替换路径的局部声明未应用: %s / %g / %g", o.Path, o.Layer.Opacity, o.Layer.Transform[2])
				}
			}
			return children()
		})
		if err != nil || !matched {
			t.Fatalf("无法读取替换路径 %s: %v", path, err)
		}
	}
	check(doc, 3)
	x := float32(7)
	if _, err := doc.SetInstanceChildGeometry(ctx, path, GeometryChange{X: &x}); err != nil {
		t.Fatal(err)
	}
	doc = reopenOccurrenceTest(t, doc)
	check(doc, x)
	if source, _ := doc.Node(shape); source.Transform[2] != 3 {
		t.Fatal("修改放置时改写了主组件的坐标")
	}
}

func TestComponentDefinitionResolverDistinguishesZeroAndUnset(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "属性定义")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	zero := encodeID(ID{})
	unset := encodeID(ID{Session: ^uint32(0), Local: ^uint32(0)})
	definition := func(id, parent any, name string) map[string]any {
		row := map[string]any{"id": id, "name": name}
		if parent != nil {
			row["parentPropDefId"] = parent
		}
		return row
	}
	ancestor := occurrenceTestLayer(t, doc, page, "FRAME", 20, 20, 0, 0, map[string]any{
		"componentPropDefs": []any{map[string]any{
			"id": zero, "name": "Parent", "type": "BOOL", "initialValue": map[string]any{"boolValue": true},
		}},
	})
	master := occurrenceTestLayer(t, doc, ancestor, "SYMBOL", 20, 20, 0, 0, map[string]any{
		"componentPropDefs": []any{
			definition(encodeID(ID{Local: 2}), zero, "Inherited"),
			definition(encodeID(ID{Local: 3}), unset, "Standalone"),
		},
	})
	missing := occurrenceTestLayer(t, doc, page, "SYMBOL", 20, 20, 0, 0, map[string]any{
		"componentPropDefs": []any{definition(encodeID(ID{Local: 2}), zero, "Missing")},
	})
	doc = reopenOccurrenceTest(t, doc)
	resolver := NewComponentDefinitionResolver(doc)
	node, _ := doc.Node(master)
	defs, err := resolver.Read(ctx, node)
	if err != nil || len(defs) != 2 {
		t.Fatalf("无法读取完整的组件属性定义: %v", err)
	}
	inherited := defs[0].(map[string]any)
	initial := ReadComponentPropertyValue(inherited, "initialValue")
	if inherited["name"] != "Inherited" || initial.Visible == nil || !*initial.Visible ||
		defs[1].(map[string]any)["initialValue"] != nil {
		t.Fatal("显式零值继承或未设置父级的语义丢失")
	}
	node, _ = doc.Node(missing)
	if _, err = resolver.Read(ctx, node); !errors.Is(err, ErrComponentDefinition) {
		t.Fatalf("缺失父属性未提供可分类的错误: %v", err)
	}
}

func TestOccurrenceRepeatedSwapAssignmentsRetainPathHistory(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "重复替换赋值")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	base := occurrenceTestLayer(t, doc, page, "SYMBOL", 20, 20, 0, 0, nil)
	previous := occurrenceTestLayer(t, doc, page, "SYMBOL", 20, 20, 0, 0, nil)
	retired := occurrenceTestLayer(t, doc, previous, "RECTANGLE", 10, 10, 0, 0, nil)
	next := occurrenceTestLayer(t, doc, page, "SYMBOL", 20, 20, 0, 0, nil)
	owner := occurrenceTestLayer(t, doc, page, "SYMBOL", 20, 20, 0, 0, nil)
	property := encodeID(ID{})
	slot := occurrenceTestLayer(t, doc, owner, "INSTANCE", 20, 20, 0, 0, map[string]any{
		"symbolData": map[string]any{"symbolID": encodeID(base)},
		"parameterConsumptionMap": map[string]any{"entries": []any{map[string]any{
			"variableField": "OVERRIDDEN_SYMBOL_ID", "variableData": map[string]any{
				"dataType": "PROP_REF", "value": map[string]any{"propRefValue": map[string]any{"defId": property}},
			},
		}}},
	})
	assign := func(target ID) map[string]any {
		return map[string]any{"defID": property, "value": map[string]any{"guidValue": encodeID(target)}}
	}
	placed := occurrenceTestLayer(t, doc, page, "INSTANCE", 20, 20, 0, 0, map[string]any{
		"symbolData":               map[string]any{"symbolID": encodeID(owner)},
		"componentPropAssignments": []any{assign(previous), assign(next)},
	})
	doc = reopenOccurrenceTest(t, doc)
	geometry, err := doc.InstanceGeometry(ctx, placed)
	if err != nil {
		t.Fatal(err)
	}
	path := []ID{slot, retired}
	geometry.Derived[InstancePathKey(path)] = InstanceEdit{Path: path}
	resolved, err := doc.ResolveInstanceEditsForReview(ctx, geometry)
	if err != nil || resolved.ReplacementAt(slot.String()) != next || len(resolved.UnmatchedDerived) != 0 || len(resolved.Derived) != 0 {
		t.Fatalf("最新赋值未生效或旧地址未被识别: %+v / %v", resolved, err)
	}
}

func TestUnreachableAssignmentDiagnosticRequiresKnownTerminalTargetScope(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "赋值目标范围")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	master := occurrenceTestLayer(t, doc, page, "SYMBOL", 40, 20, 0, 0, nil)
	missing := ID{Session: 7, Local: 98}
	ambiguous := ID{Session: 7, Local: 97}
	for range 2 {
		occurrenceTestLayer(t, doc, master, "FRAME", 10, 10, 0, 0, map[string]any{"overrideKey": encodeID(ambiguous)})
	}
	dangling := occurrenceTestLayer(t, doc, master, "INSTANCE", 10, 10, 0, 0, map[string]any{"symbolData": map[string]any{"symbolID": encodeID(missing)}})
	owner := occurrenceTestLayer(t, doc, page, "INSTANCE", 40, 20, 0, 0, map[string]any{"symbolData": map[string]any{"symbolID": encodeID(master)}})
	doc = reopenOccurrenceTest(t, doc)
	literal := []any{map[string]any{"defID": encodeID(ID{Session: 7, Local: 1}), "value": map[string]any{"boolValue": false}}}
	bad := []any{map[string]any{"defID": encodeID(ID{Session: 7, Local: 1}), "value": map[string]any{}}}
	for _, sample := range []struct {
		name string
		edit InstanceEdit
		safe bool
	}{
		{"isolated", InstanceEdit{Path: []ID{missing}, ComponentAssignments: literal}, true},
		{"intermediate", InstanceEdit{Path: []ID{missing, missing}, ComponentAssignments: literal}, false},
		{"missing dependency", InstanceEdit{Path: []ID{dangling, missing}, ComponentAssignments: literal}, false},
		{"ambiguous", InstanceEdit{Path: []ID{ambiguous}, ComponentAssignments: literal}, false},
		{"unknown assignment", InstanceEdit{Path: []ID{missing}, ComponentAssignments: bad}, false},
		{"mixed style", InstanceEdit{Path: []ID{missing}, ComponentAssignments: literal, StrokeWeight: new(float32(2))}, false},
	} {
		t.Run(sample.name, func(t *testing.T) {
			key := InstancePathKey(sample.edit.Path)
			g := InstanceGeometry{Owner: owner, Definition: master, Overrides: map[string]InstanceEdit{key: sample.edit}}
			resolved, err := doc.ResolveInstanceEdits(ctx, g)
			if !sample.safe {
				if err == nil {
					t.Fatal("严格读取接受了未验证的路径")
				}
				return
			}
			if err != nil || !slices.Equal(resolved.UnmatchedAssignments, []string{key}) || len(resolved.Overrides) != 0 {
				t.Fatalf("未记录确实没有目标的纯赋值: %v / %v", resolved.UnmatchedAssignments, err)
			}
		})
	}
}

func TestOccurrenceSwapUsesDeclaringLayoutSnapshot(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "换版布局")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	stack := map[string]any{"stackMode": "VERTICAL", "stackPrimarySizing": "FIXED"}
	old := occurrenceTestLayer(t, doc, page, "SYMBOL", 80, 56, 0, 0, stack)
	oldChild := occurrenceTestLayer(t, doc, old, "RECTANGLE", 20, 12, 17, 0, nil)
	replacement := occurrenceTestLayer(t, doc, page, "SYMBOL", 100, 48, 0, 0, map[string]any{
		"stackMode": "VERTICAL", "stackPrimarySizing": "FIXED", "minSize": encodeOptionalSize(0, 48),
	})
	newChild := occurrenceTestLayer(t, doc, replacement, "RECTANGLE", 94, 24, 3, 0, nil)
	peer := occurrenceTestLayer(t, doc, replacement, "RECTANGLE", 20, 24, 3, 24, nil)
	assembly := occurrenceTestLayer(t, doc, page, "SYMBOL", 80, 56, 0, 0, nil)
	placed := occurrenceTestLayer(t, doc, assembly, "INSTANCE", 80, 56, 0, 0, map[string]any{
		"minSize": encodeOptionalSize(0, 56), "symbolData": map[string]any{"symbolID": encodeID(old)},
		"derivedSymbolDataLayoutVersion": int32(1),
		"derivedSymbolData": []any{map[string]any{
			"guidPath": occurrenceTestPath(oldChild), "size": map[string]any{"x": float32(70), "y": float32(12)},
			"transform": encodeMatrix([6]float32{1, 0, 5, 0, 1, 0}),
		}},
	})
	makeRoot := func(version int32, recordChild bool, cachedMin, explicitMin float32) ID {
		claim := map[string]any{"guidPath": occurrenceTestPath(placed), "overriddenSymbolID": encodeID(replacement)}
		if explicitMin != 0 {
			claim["minSize"] = encodeOptionalSize(0, explicitMin)
		}
		derived := []any{
			map[string]any{"guidPath": occurrenceTestPath(placed), "minSize": encodeOptionalSize(0, cachedMin),
				"size": map[string]any{"x": float32(80), "y": float32(48)}},
			map[string]any{"guidPath": occurrenceTestPath(placed, peer),
				"transform": encodeMatrix([6]float32{1, 0, 4, 0, 1, 24})},
		}
		if recordChild {
			derived = append(derived, map[string]any{"guidPath": occurrenceTestPath(placed, newChild),
				"size": map[string]any{"x": float32(74), "y": float32(24)}})
		}
		return occurrenceTestLayer(t, doc, page, "INSTANCE", 80, 56, 0, 0, map[string]any{
			"symbolData":                     map[string]any{"symbolID": encodeID(assembly), "symbolOverrides": []any{claim}},
			"derivedSymbolDataLayoutVersion": version, "derivedSymbolData": derived,
		})
	}
	valid := makeRoot(1, true, 48, 0)
	noGeometry, unknownVersion := makeRoot(1, false, 48, 0), makeRoot(2, true, 56, 0)
	wrongLimit, explicitLimit := makeRoot(1, true, 47, 0), makeRoot(1, true, 48, 55)
	doc = reopenOccurrenceTest(t, doc)
	layers := make(map[ID]InstanceOccurrence)
	walk := func(root ID) error {
		clear(layers)
		return doc.WalkInstance(ctx, root, func(o InstanceOccurrence, children func() error) error {
			layers[o.Layer.ID] = o
			if err := o.CheckDerivedPresentation(ctx, doc, false); err != nil {
				return err
			}
			return children()
		})
	}
	if err := walk(valid); err != nil {
		t.Fatal(err)
	}
	item, child := layers[placed], layers[newChild].Layer
	if item.Definition != replacement || item.Layer.Height != 48 || item.Layer.SizeLimits.MinHeight == nil ||
		*item.Layer.SizeLimits.MinHeight != 56 || child.Width != 74 || child.Transform[2] != 3 ||
		layers[peer].Layer.Transform[2] != 4 || layers[oldChild].Layer.ID != (ID{}) {
		t.Fatalf("换版丢失有效子层、稀疏几何或作者限制: %v / %v", item.Layer, child)
	}
	if err := walk(placed); err != nil || layers[oldChild].Layer.Width != 70 || layers[oldChild].Layer.Transform[2] != 5 {
		t.Fatalf("换版影响了原主组件的放置: %v / %v", layers[oldChild].Layer, err)
	}
	for _, bad := range []struct {
		root ID
		want string
	}{
		{noGeometry, "缺少有效的派生尺寸和坐标"},
		{unknownVersion, "缺少有效的派生尺寸和坐标"},
		{wrongLimit, `派生字段 "minSize" 尚未支持`},
		{explicitLimit, `派生字段 "minSize" 尚未支持`},
	} {
		if err := walk(bad.root); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("实例 %s 应报告 %s，得到 %v", bad.root, bad.want, err)
		}
	}
}

func TestPlacedStrokeWidthNeedsTheSelectedOriginalContour(t *testing.T) {
	path := GeometryPath{Commands: []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 4}, WindingRule: "NONZERO"}
	paths := []GeometryPath{path}
	cache := InstanceEdit{StrokeGeometry: paths, CachedPresentation: map[string]any{"strokeWeight": float32(1.175)}}
	source := Node{Kind: "VECTOR", StrokeAlign: "CENTER", StrokeWeight: .97916677}
	shape := StrokeShape{Outlines: paths}
	check := func(active bool, shape StrokeShape) error {
		return cache.checkDerivedPresentation(source, nil, 1, true, &shape, active)
	}
	if err := check(true, shape); err != nil {
		t.Fatal(err)
	}
	if err := check(false, shape); err == nil {
		t.Fatal("unselected contour accepted")
	}
	if err := check(true, StrokeShape{}); err == nil {
		t.Fatal("stroke width was ignored on a centerline")
	}
	shape.Dashes = []float32{2, 2}
	if err := check(true, shape); err == nil {
		t.Fatal("dash centerline accepted")
	}
}

func TestSpaceBetweenSwapRetainsAuthoredGapWithReplacementCache(t *testing.T) {
	scale := float32(.69104755)
	master := Node{Kind: "SYMBOL", Stack: StackLayout{Direction: "HORIZONTAL", Justify: "SPACE_BETWEEN", Gap: 43}}
	node := Node{Kind: "FRAME", Stack: StackLayout{Direction: "HORIZONTAL", Gap: 6 * scale}}
	cache := InstanceEdit{Size: &[2]float32{121.62437, 22.29257}, CachedPresentation: map[string]any{"stackSpacing": 43 * scale}}
	check := func(version int32) error {
		return cache.WithSwapLayoutEvidence(InstanceEdit{}, InstanceLayoutSnapshot{Version: version}, master, node.Stack, scale, 1).CheckDerivedPresentation(node, InstanceEdit{}, 1, false, nil)
	}
	if err := check(1); err != nil {
		t.Fatal(err)
	}
	if err := check(2); err == nil {
		t.Fatal("unknown geometry version accepted")
	}
	cache.CachedPresentation["stackSpacing"] = float32(42) * scale
	if err := check(1); err == nil {
		t.Fatal("unrelated cached gap accepted")
	}
}

func TestSwappedOppositeStackKeepsItsAuthoredPadding(t *testing.T) {
	const scale = float32(.6034483)
	master := Node{ID: ID{4170, 15879}, Kind: "SYMBOL", Stack: StackLayout{Direction: "VERTICAL"}}
	node := Node{Kind: "INSTANCE", Stack: StackLayout{Direction: "HORIZONTAL", Padding: [4]float32{8 * scale, 0, 8 * scale, 0}}}
	edit := InstanceEdit{Size: &[2]float32{67.44828, 28.965517}, CachedPresentation: map[string]any{"stackPaddingBottom": float32(0)}}
	claim := InstanceEdit{Replacement: new(master.ID)}
	check := func(version int32) error {
		return edit.WithSwapLayoutEvidence(claim, InstanceLayoutSnapshot{Version: version}, master, node.Stack, scale, 1).CheckDerivedPresentation(node, claim, 1, false, nil)
	}
	if err := check(1); err != nil {
		t.Fatal(err)
	}
	if err := check(2); err == nil {
		t.Fatal("accepted unknown snapshot")
	}
	edit.CachedPresentation["stackPaddingBottom"] = float32(2)
	if err := check(1); err == nil {
		t.Fatal("accepted padding from neither source")
	}
}
