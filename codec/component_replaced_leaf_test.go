package codec

import "testing"

func TestMaterialExamplesReplacedDividerUsesOuterPlacement(t *testing.T) {
	ctx := t.Context()
	doc, err := OpenDocument(ctx, openFixture(t, "material3"))
	if err != nil {
		t.Fatal(err)
	}
	root, divider, line := ID{56577, 11485}, ID{51964, 65416}, ID{51816, 5871}
	geometry, err := doc.InstanceGeometry(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	record := geometry.Derived[InstancePathKey([]ID{divider, line})]
	if record.Size == nil || *record.Size != [2]float32{753, 0} || record.Transform == nil || record.Transform[2] != 24 {
		t.Fatalf("缺少完整的原稿分隔线几何 %+v", record)
	}
	found := false
	err = doc.WalkInstance(ctx, root, func(item InstanceOccurrence, children func() error) error {
		if item.Path == InstancePathKey([]ID{root, divider, line}) {
			n := item.Layer
			found = n.Kind == "LINE" && n.Width == 753 && n.Height == 0 && n.Transform == *record.Transform
		}
		return children()
	})
	if err != nil || !found {
		t.Fatalf("最终放置没有沿用外层保存的分隔线几何: %t / %v", found, err)
	}
}

func TestMaterialReplacedChildrenRetainSourceBoundsWithoutGeometricDelta(t *testing.T) {
	ctx := t.Context()
	doc, err := OpenDocument(ctx, openFixture(t, "material3"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		root ID
		path string
		w, h float32
	}{
		{ID{58001, 61101}, "58001:61101/57998:46677/57998:46373/58673:12356", 48, 56},
		{ID{59106, 13320}, "59106:13320/59106:13188/59106:13375", 32, 40},
	} {
		found := false
		err := doc.WalkInstance(ctx, tc.root, func(layer InstanceOccurrence, children func() error) error {
			if layer.Path == tc.path {
				n := layer.Layer
				found = n.Width == tc.w && n.Height == tc.h && n.Transform[2] == 0 && n.Transform[5] == 0
			}
			return children()
		})
		if err != nil || !found {
			t.Fatalf("实例 %s 的原始稀疏放置失真: %t / %v", tc.path, found, err)
		}
	}
}
