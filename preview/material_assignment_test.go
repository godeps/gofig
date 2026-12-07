//go:build gofig_native && cgo

package preview

import (
	"bytes"
	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
	"slices"
	"testing"
)

func TestMaterialDialogPreservesUnreachableAssignments(t *testing.T) {
	ctx := t.Context()
	doc := openSizingFixture(t, "material3.fig")
	renderer := cornerTestRenderer(t)
	owner := sizingID(t, "50723:10962")
	sibling := sizingID(t, "50723:10946")
	inspect := func(doc *figcodec.Document, id figcodec.ID) []byte {
		t.Helper()
		var source []byte
		if err := doc.VisitFields(ctx, id, func(field *kiwi.Field, raw []byte) error {
			if field.Name == "symbolData" {
				source = bytes.Clone(raw)
			}
			return nil
		}); err != nil || len(source) == 0 {
			t.Fatalf("缺少 %s 的源覆盖: %v", id, err)
		}
		geometry, err := doc.InstanceGeometry(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		orphan := geometry.Overrides["57994:2265"]
		if len(orphan.ComponentAssignments) != 2 {
			t.Fatal("源稿应保留旧的布尔和文字赋值")
		}
		geometry, err = doc.ResolveInstanceEdits(ctx, geometry)
		if err != nil || !slices.Equal(geometry.UnmatchedAssignments, []string{"57994:2265"}) {
			t.Fatalf("孤立源路径诊断错误: %v / %v", geometry.UnmatchedAssignments, err)
		}
		var count int
		var label, hiddenIcon bool
		err = doc.WalkInstance(ctx, id, func(o figcodec.InstanceOccurrence, children func() error) error {
			count++
			n := o.Layer
			if n.Kind == "TEXT" && n.Name == "Label" {
				label = n.Visible && n.Text == "Action 2"
			}
			if n.Name == "Icon" {
				hiddenIcon = !n.Visible
			}
			return children()
		})
		if err != nil || count != 6 || !label || !hiddenIcon {
			t.Fatalf("实例 %s 应含六项、可见的 Action 2 和隐藏图标: %d / %t / %t / %v", id, count, label, hiddenIcon, err)
		}
		return source
	}
	raw := inspect(doc, owner)
	siblingRaw := inspect(doc, sibling)
	view := sizingViewport(t, doc, owner, 85, 48)
	png := func(doc *figcodec.Document) []byte {
		t.Helper()
		frame, err := Frame(ctx, doc, owner, view)
		if err != nil {
			t.Fatal(err)
		}
		result, err := renderer.PNG(ctx, frame)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	before := png(doc)
	opacity := float32(.4)
	if err := doc.SetGeometry(ctx, owner, figcodec.GeometryChange{Opacity: &opacity}); err != nil {
		t.Fatal(err)
	}
	after := png(doc)
	if bytes.Equal(before, after) {
		t.Fatal("改变按钮自身透明度后可见文字的像素没有变化")
	}
	reopened := saveSizingFixture(t, doc)
	if !bytes.Equal(raw, inspect(reopened, owner)) || !bytes.Equal(siblingRaw, inspect(reopened, sibling)) || !bytes.Equal(after, png(reopened)) {
		t.Fatal("重开后源覆盖、相邻实例或按钮像素改变")
	}
}
