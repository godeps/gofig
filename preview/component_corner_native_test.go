//go:build gofig_native && cgo

package preview

import (
	"bytes"
	"reflect"
	"slices"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func TestNativeMaterialSwitchDefaultVectorSmoothing(t *testing.T) {
	ctx := t.Context()
	doc := openEffectFixture(t, "material3")
	renderer := nativeEffectRenderer(t)
	owner := figcodec.ID{Session: 54446, Local: 25326}
	icon := figcodec.ID{Session: 54616, Local: 25404}
	path := owner.String() + "/" + icon.String()
	read := func(doc *figcodec.Document) (figcodec.InstanceEdit, figcodec.InstanceEdit) {
		t.Helper()
		geometry, err := doc.InstanceGeometry(ctx, owner)
		if err != nil {
			t.Fatal(err)
		}
		authored, saved := geometry.Overrides[icon.String()], geometry.Derived[icon.String()]
		if authored.IsDerivedRecord() || authored.CornerSmoothing == nil || *authored.CornerSmoothing != 0 ||
			!saved.IsDerivedRecord() || saved.Transform == nil || len(saved.FillGeometry) != 1 || len(authored.FillGeometry) != 0 {
			t.Fatal("Switch 图标的显式平滑度声明或派生几何丢失")
		}
		return authored, saved
	}
	render := func(doc *figcodec.Document) []byte {
		t.Helper()
		view := NewLayoutView(doc, renderer)
		node, err := view.Node(ctx, owner)
		if err != nil {
			t.Fatal(err)
		}
		build := frameBuilder{doc: doc, styles: view.styles, layout: view, images: make(map[string][]byte),
			frame: figrender.Frame{Width: 24, Height: 24, BackgroundARGB: 0xff000000}}
		var masks paintMasks
		parent := [6]float32{1, 0, 4 - node.Transform[2], 0, 1, 4 - node.Transform[5]}
		if err := build.visitInstance(ctx, node, parent, &masks); err != nil {
			t.Fatal(err)
		}
		masks.finish(&build)
		_, saved := read(doc)
		if !slices.ContainsFunc(build.frame.Draws, func(draw figrender.Draw) bool {
			return draw.Op == figrender.Path && bytes.Equal(draw.Encoded, saved.FillGeometry[0].Commands)
		}) {
			t.Fatal("Switch 图标未使用派生填充轮廓")
		}
		return compareEffectPixels(t, renderer, build.frame, nil, 0)
	}
	before, saved := read(doc)
	source, found := doc.Node(icon)
	if !found || source.Kind != "VECTOR" || source.CornerSmoothing != 0 || source.Radius != 0 || source.IndependentCorners {
		t.Fatal("缺少使用默认圆角字段的图标源")
	}
	active := before
	active.CornerSmoothing = new(float32(.4))
	if err := active.CheckOccurrenceAppearance(source, active.ApplyAppearance(source, 1)); err == nil {
		t.Fatal("活动的矢量平滑度覆盖被误接受")
	}
	original := render(doc)
	x := saved.Transform[2] + 1
	if _, err := doc.SetInstanceChildGeometry(ctx, path, figcodec.GeometryChange{X: &x}); err != nil {
		t.Fatal(err)
	}
	moved := render(doc)
	if bytes.Equal(original, moved) {
		t.Fatal("实例子层的位移未反映在 PNG 中")
	}
	doc = reopenEffectFixture(t, doc)
	authored, reopened := read(doc)
	if reopened.Transform[2] != x || !reflect.DeepEqual(before, authored) ||
		!reflect.DeepEqual(saved.FillGeometry, reopened.FillGeometry) || !bytes.Equal(moved, render(doc)) {
		t.Fatal("重开后显式默认值、派生位移、轮廓或像素发生变化")
	}
}
