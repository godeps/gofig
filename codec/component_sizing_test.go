package codec

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/godeps/gofig/codec/kiwi"
)

func TestOccurrenceSizeLimitsFollowDeclaringScope(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "实例尺寸限制")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	unbounded := float32(math.Inf(1))
	master := occurrenceTestLayer(t, doc, page, "SYMBOL", 20, 20, 0, 0, map[string]any{
		"minSize": encodeOptionalSize(8, 5), "maxSize": encodeOptionalSize(100, unbounded),
	})
	leaf := occurrenceTestLayer(t, doc, master, "RECTANGLE", 5, 4, 2, 3, map[string]any{
		"minSize": encodeOptionalSize(1, 2), "maxSize": encodeOptionalSize(8, 9),
	})
	assembly := occurrenceTestLayer(t, doc, page, "SYMBOL", 80, 40, 0, 0, nil)
	left := occurrenceTestLayer(t, doc, assembly, "INSTANCE", 40, 40, 0, 0, map[string]any{
		"maxSize": encodeOptionalSize(45, unbounded),
		"symbolData": map[string]any{"symbolID": encodeID(master), "uniformScaleFactor": float32(2), "symbolOverrides": []any{
			map[string]any{"guidPath": occurrenceTestPath(master), "minSize": encodeOptionalSize(0, 4)},
			map[string]any{"guidPath": occurrenceTestPath(leaf), "minSize": encodeOptionalSize(0, 3), "maxSize": encodeOptionalSize(7, 9)},
		}},
	})
	right := occurrenceTestLayer(t, doc, assembly, "INSTANCE", 40, 40, 40, 0, map[string]any{
		"minSize":    map[string]any{},
		"symbolData": map[string]any{"symbolID": encodeID(master), "uniformScaleFactor": float32(2)},
	})
	root := occurrenceTestLayer(t, doc, page, "INSTANCE", 240, 120, 0, 0, map[string]any{
		"symbolData": map[string]any{"symbolID": encodeID(assembly), "uniformScaleFactor": float32(3), "symbolOverrides": []any{
			map[string]any{"guidPath": occurrenceTestPath(left), "minSize": encodeOptionalSize(9, 0)},
			map[string]any{"guidPath": occurrenceTestPath(left, leaf), "maxSize": encodeOptionalSize(15, -1)},
		}},
		"derivedSymbolData": []any{
			map[string]any{"guidPath": occurrenceTestPath(left, leaf), "size": map[string]any{"x": float32(46), "y": float32(24)}},
		},
	})
	doc = reopenOccurrenceTest(t, doc)
	placed := make(map[string]InstanceOccurrence)
	if err := doc.WalkInstance(ctx, root, func(o InstanceOccurrence, children func() error) error {
		placed[o.Path] = o
		return children()
	}); err != nil {
		t.Fatal(err)
	}
	standalone, err := doc.InstanceRoot(ctx, left)
	if err != nil {
		t.Fatal(err)
	}
	want := func(minX, minY, maxX, maxY *float32) SizeLimits {
		return SizeLimits{MinWidth: minX, MinHeight: minY, MaxWidth: maxX, MaxHeight: maxY}
	}
	for _, sample := range []struct {
		node Node
		size [2]float32
		want SizeLimits
	}{
		{standalone.Layer, [2]float32{40, 40}, want(nil, new(float32(8)), new(float32(45)), nil)},
		{placed[InstancePathKey([]ID{root, left})].Layer, [2]float32{120, 120}, want(new(float32(27)), nil, new(float32(135)), nil)},
		{placed[InstancePathKey([]ID{root, left, leaf})].Layer, [2]float32{46, 24}, want(nil, new(float32(18)), new(float32(45)), nil)},
		{placed[InstancePathKey([]ID{root, right})].Layer, [2]float32{120, 120}, want(nil, nil, new(float32(600)), nil)},
		{placed[InstancePathKey([]ID{root, right, leaf})].Layer, [2]float32{30, 24}, want(new(float32(6)), new(float32(12)), new(float32(48)), new(float32(54)))},
	} {
		if !sample.node.SizeLimits.Equal(sample.want) || [2]float32{sample.node.Width, sample.node.Height} != sample.size {
			t.Fatalf("图层 %s 的放置尺寸或限制错位: %gx%g %+v", sample.node.ID, sample.node.Width, sample.node.Height, sample.node.SizeLimits)
		}
	}
	original, _ := doc.Node(leaf)
	if !original.SizeLimits.Equal(want(new(float32(1)), new(float32(2)), new(float32(8)), new(float32(9)))) {
		t.Fatal("展开改写了共享源的尺寸限制")
	}
	raw, _ := doc.Node(left)
	parent := Node{Stack: StackLayout{Direction: "HORIZONTAL"}}
	flex, err := doc.flexItem(ctx, &parent, &raw, false)
	if err != nil || flex.Limits.MinWidth != nil || flex.Limits.MinHeight == nil || *flex.Limits.MinHeight != 8 ||
		flex.Limits.MaxWidth == nil || *flex.Limits.MaxWidth != 45 || flex.Width != 40 {
		t.Fatalf("父容器重排没有使用实例生效的限制: %+v / %v", flex, err)
	}
}

func TestOccurrenceSizeLimitsRespectAbsoluteAndSavedFlow(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "自动布局尺寸限制")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	master := occurrenceTestLayer(t, doc, page, "SYMBOL", 50, 20, 0, 0, map[string]any{
		"stackMode": "HORIZONTAL", "stackPrimarySizing": "FIXED",
	})
	flow := occurrenceTestLayer(t, doc, master, "RECTANGLE", 20, 10, 0, 0, nil)
	floating := occurrenceTestLayer(t, doc, master, "RECTANGLE", 10, 10, 30, 0, map[string]any{
		"stackPositioning": "ABSOLUTE", "horizontalConstraint": "MAX",
	})
	floatingStack := occurrenceTestLayer(t, doc, master, "FRAME", 10, 10, 40, 0, map[string]any{
		"stackPositioning": "ABSOLUTE", "stackMode": "HORIZONTAL", "stackPrimarySizing": "FIXED",
	})
	occurrenceTestLayer(t, doc, floatingStack, "RECTANGLE", 10, 10, 0, 0, nil)
	makeRoot := func(child ID, limit float32, version int32) ID {
		row := map[string]any{"guidPath": occurrenceTestPath(child), "maxSize": encodeOptionalSize(limit, -1)}
		if child == floating {
			row["stackPositioning"] = "ABSOLUTE"
		}
		if child == floatingStack {
			row["size"] = map[string]any{"x": float32(8), "y": float32(10)}
		}
		return occurrenceTestLayer(t, doc, page, "INSTANCE", 50, 20, 0, 0, map[string]any{
			"derivedSymbolDataLayoutVersion": version,
			"symbolData":                     map[string]any{"symbolID": encodeID(master), "symbolOverrides": []any{row}},
		})
	}
	absolute, saved, mixed, malformed := makeRoot(floating, 0, 0), makeRoot(flow, 12, 1), makeRoot(flow, 12, 0), makeRoot(floating, float32(math.NaN()), 0)
	nested := makeRoot(floatingStack, 8, 0)
	doc = reopenOccurrenceTest(t, doc)
	for _, sample := range []struct {
		id, child       ID
		width, x, limit float32
		fail            string
	}{
		{absolute, floating, 10, 30, 0, ""},
		{saved, flow, 20, 0, 12, ""},
		{mixed, flow, 0, 0, 0, "需要重新计算自动布局"},
		{nested, floatingStack, 0, 0, 0, "需要重新计算自动布局"},
		{malformed, floating, 0, 0, 0, `"maxSize" 的尺寸限制无效`},
	} {
		var placed Node
		err := doc.WalkInstance(ctx, sample.id, func(o InstanceOccurrence, children func() error) error {
			if o.Layer.ID == sample.child {
				placed = o.Layer
			}
			return children()
		})
		if sample.fail != "" {
			if err == nil || !strings.Contains(err.Error(), sample.fail) {
				t.Fatalf("用例 %s 缺少 %q 诊断: %v", sample.id, sample.fail, err)
			}
			continue
		}
		if err != nil || placed.Width != sample.width || placed.Transform[2] != sample.x ||
			placed.SizeLimits.MaxWidth == nil || *placed.SizeLimits.MaxWidth != sample.limit || placed.SizeLimits.MaxHeight != nil {
			t.Fatalf("用例 %s 未保留限制和原放置: %+v / %v", sample.id, placed, err)
		}
	}
}

func TestMaterialAppBarsExplicitMaxSizeRoundTrip(t *testing.T) {
	ctx := t.Context()
	archive := openFixture(t, "material3")
	master, owner, child := ID{52977, 33948}, ID{58116, 19769}, ID{52977, 33953}
	path := InstancePathKey([]ID{owner, child})
	file, err := os.Create(filepath.Join(t.TempDir(), "material-layout.fig"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	check := func(doc *Document, maxWidth, x float32) {
		t.Helper()
		source, _ := doc.Node(master)
		if source.SizeLimits.MaxWidth == nil || *source.SizeLimits.MaxWidth != maxWidth || source.Width != 360 || source.Height != 56 {
			t.Fatalf("母版尺寸或限制不符: %+v", source)
		}
		g, err := doc.InstanceGeometry(ctx, owner)
		claim, ok := g.Overrides[master.String()].Presentation["maxSize"].(map[string]any)
		if err != nil || !ok || len(claim) != 0 {
			t.Fatalf("原始显式清除声明丢失: %v / %v", claim, err)
		}
		var positioned bool
		err = doc.WalkInstance(ctx, owner, func(o InstanceOccurrence, children func() error) error {
			if o.Path == owner.String() && (o.Layer.Width != 292 || o.Layer.Height != 56 || o.Layer.SizeLimits != (SizeLimits{})) {
				t.Fatalf("放置根应清除最大尺寸并保留 292×56: %+v", o.Layer)
			}
			if o.Path == path {
				positioned = o.Layer.LayoutAbsolute && o.Layer.Transform[2] == x && o.Layer.Width == 48
			}
			return children()
		})
		if err != nil || !positioned {
			t.Fatalf("放置的绝对定位层未保留: %t / %v", positioned, err)
		}
	}
	var symbolData []byte
	func() {
		doc, err := OpenDocument(ctx, archive)
		if err != nil {
			t.Fatal(err)
		}
		check(doc, 720, 240)
		symbolData = materialSizingField(t, doc, owner, "symbolData")
		if err := doc.SetSizeLimits(ctx, master, SizeLimits{MaxWidth: new(float32(640))}); err != nil {
			t.Fatal(err)
		}
		if _, err := doc.SetInstanceChildGeometry(ctx, path, GeometryChange{X: new(float32(236))}); err != nil {
			t.Fatal(err)
		}
		if err := doc.Write(ctx, file); err != nil {
			t.Fatal(err)
		}
	}()
	runtime.GC()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	saved, err := OpenArchive(file, info.Size())
	if err != nil {
		t.Fatal(err)
	}
	doc, err := OpenDocument(ctx, saved)
	if err != nil {
		t.Fatal(err)
	}
	check(doc, 640, 236)
	if !bytes.Equal(symbolData, materialSizingField(t, doc, owner, "symbolData")) {
		t.Fatal("编辑改写了原始实例覆盖")
	}
	assertMaterialArchiveResources(t, archive, saved)
}

func materialSizingField(t *testing.T, doc *Document, id ID, name string) []byte {
	t.Helper()
	var payload []byte
	if err := doc.VisitFields(t.Context(), id, func(field *kiwi.Field, raw []byte) error {
		if field.Name == name {
			payload = bytes.Clone(raw)
		}
		return nil
	}); err != nil || len(payload) == 0 {
		t.Fatalf("缺少原始字段 %s/%s: %v", id, name, err)
	}
	return payload
}

func TestMaterialDateFocusClearsAspectRatio(t *testing.T) {
	ctx := t.Context()
	doc, err := OpenDocument(ctx, openFixture(t, "material3"))
	if err != nil {
		t.Fatal(err)
	}
	owner, master := ID{58719, 36797}, ID{58683, 23015}
	g, err := doc.InstanceGeometry(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	claim, ok := g.Overrides[master.String()].Presentation["targetAspectRatio"].(map[string]any)
	if !ok || len(claim) != 0 {
		t.Fatalf("expected an explicit empty ratio, got %#v", claim)
	}
	var visited bool
	err = doc.WalkInstance(ctx, owner, func(o InstanceOccurrence, children func() error) error {
		if o.Path == owner.String() {
			visited = true
			if o.Layer.TargetAspectRatio != nil || o.Layer.Width != 54 || o.Layer.Height != 43 {
				t.Fatalf("focus placement: %v x %v, ratio %v", o.Layer.Width, o.Layer.Height, o.Layer.TargetAspectRatio)
			}
		}
		return children()
	})
	if err != nil || !visited {
		t.Fatalf("focus placement visited=%t, error=%v", visited, err)
	}
	if matchesPlacedAspectRatio(Node{TargetAspectRatio: &AspectRatioTarget{X: 1, Y: 1}}, claim) ||
		matchesPlacedAspectRatio(Node{}, nil) || matchesPlacedAspectRatio(Node{}, map[string]any{"unexpected": true}) {
		t.Fatal("accepted a conflicting or malformed aspect-ratio declaration")
	}
}
