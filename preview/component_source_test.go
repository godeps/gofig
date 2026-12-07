package preview

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
)

func TestOccurrenceLayoutGuideClear(t *testing.T) {
	check := func(value any) error {
		return checkInstanceEdit(figcodec.Node{Kind: "FRAME"}, figcodec.InstanceEdit{Presentation: map[string]any{"layoutGrids": value}})
	}
	if err := check([]any{}); err != nil {
		t.Fatalf("空辅助线覆盖应可绘制: %v", err)
	}
	for _, value := range []any{[]any{map[string]any{"pattern": "GRID"}}, false} {
		if err := check(value); err == nil || !strings.Contains(err.Error(), "layoutGrids") {
			t.Fatalf("无法绘制的辅助线覆盖应拒绝: %v / %v", value, err)
		}
	}
}

func TestMaterialMissingComponentSurvivesFullArchiveEdit(t *testing.T) {
	ctx := t.Context()
	instance := figcodec.ID{Session: 51744, Local: 5053}
	target := figcodec.ID{Session: 53502, Local: 35238}
	textLayer := figcodec.ID{Session: 53501, Local: 35089}
	shapeLayer := figcodec.ID{Session: 53501, Local: 35088}
	fillStyle := figcodec.ID{Session: 53699, Local: 35865}
	textStyle := figcodec.ID{Session: 53699, Local: 36029}
	view := Viewport{Bounds: figcodec.Bounds{Width: 65, Height: 40}, Width: 65, Height: 40}

	read := func(doc *figcodec.Document) (figcodec.InstanceSource, []kiwi.EncodedField) {
		t.Helper()
		if _, found := doc.Node(target); found {
			t.Fatalf("主组件 %s 出现在活动记录中", target)
		}
		source, err := doc.InstanceSource(ctx, instance)
		if err != nil || source.Instance != instance || source.MainSymbol != target ||
			source.Size == nil || *source.Size != [2]float32{65, 40} || len(source.Overrides) != 2 || len(source.Derived) != 2 {
			t.Fatalf("实例源证据不符: %+v / %v", source, err)
		}
		override, derived := source.Overrides[0], source.Derived[1]
		if !slices.Equal(override.Path, []figcodec.ID{textLayer}) || override.Text == nil || *override.Text != "Action" ||
			override.FillStyle == nil || *override.FillStyle != fillStyle || override.TextStyle == nil || *override.TextStyle != textStyle ||
			!slices.Equal(source.Overrides[1].Path, []figcodec.ID{target}) || !slices.Equal(source.Derived[0].Path, []figcodec.ID{shapeLayer}) ||
			!slices.Equal(derived.Path, []figcodec.ID{textLayer}) || derived.Size == nil || *derived.Size != [2]float32{41, 20} ||
			!slices.Contains(derived.Fields, "derivedTextData") {
			t.Fatalf("子层的覆盖、共享样式或派生记录不符: %+v / %+v", source.Overrides, source.Derived)
		}
		// 发布版 worker 在选页和节点数量限制处拒绝原归档。这里只验证低层放置和原始记录。
		diagnostic := doc.CheckInstanceDependency(ctx, instance)
		missing, ok := errors.AsType[*figcodec.MissingComponentError](diagnostic)
		if !ok || missing.Instance != instance || missing.Target != target || !reflect.DeepEqual(missing.Source, source) ||
			strings.Contains(diagnostic.Error(), "Action") {
			t.Fatalf("显式依赖诊断没有保留原始证据: %v", diagnostic)
		}
		frame, err := Frame(ctx, doc, instance, view)
		if err != nil || frame.Width != 65 || frame.Height != 40 {
			t.Fatalf("缺主件时预览应保留放置边界: %+v / %v", frame, err)
		}
		var fields []kiwi.EncodedField
		if err := doc.VisitFields(ctx, instance, func(field *kiwi.Field, raw []byte) error {
			fields = append(fields, kiwi.EncodedField{Field: field, Data: bytes.Clone(raw)})
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return source, fields
	}

	edited := figcodec.ID{Session: 51744, Local: 5050}
	const name = "完整归档回归"
	file, err := os.Create(filepath.Join(t.TempDir(), "edited.fig"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	write := func() (figcodec.InstanceSource, []kiwi.EncodedField) {
		doc := openEffectFixture(t, "material3")
		source, fields := read(doc)
		if err := doc.Rename(ctx, edited, name); err != nil {
			t.Fatal(err)
		}
		if err := doc.Write(ctx, file); err != nil {
			t.Fatal(err)
		}
		return source, fields
	}
	before, originalFields := write()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(file, info.Size())
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := figcodec.OpenDocument(ctx, archive)
	if err != nil {
		t.Fatal(err)
	}
	if layer, ok := reopened.Node(edited); !ok || layer.Name != name {
		t.Fatalf("独立的图层修改没有写回: %+v", layer)
	}
	after, savedFields := read(reopened)
	sameField := func(left, right kiwi.EncodedField) bool {
		return left.Field.Name == right.Field.Name && bytes.Equal(left.Data, right.Data)
	}
	if !reflect.DeepEqual(before, after) || !slices.EqualFunc(originalFields, savedFields, sameField) {
		t.Fatal("写回其他图层时改变了实例源字段或其原始子覆盖")
	}
}
