package codec

import (
	"slices"
	"testing"
)

func TestNuxtAvatarKeepsPlacedDashPattern(t *testing.T) {
	ctx := t.Context()
	doc, err := OpenDocument(ctx, openFixture(t, "nuxtui"))
	if err != nil {
		t.Fatal(err)
	}
	id := ID{Session: 1705, Local: 24053}
	var found bool
	err = doc.WalkInstance(ctx, id, func(o InstanceOccurrence, next func() error) error {
		if o.Path != id.String() {
			return next()
		}
		found = true
		shape, err := doc.OccurrenceStrokeShape(ctx, o)
		if err != nil {
			return err
		}
		if !slices.Equal(shape.Dashes, []float32{10, 10}) || len(shape.Outlines) != 0 {
			t.Fatalf("实例没有用保存的 10/10 间隔重绘描边: %+v", shape)
		}
		// 更外层声明以其自身的单位替换间隔，空声明清除继承的虚线。
		o.Edits = append(slices.Clone(o.Edits), InstanceEdit{DashPattern: []any{float32(3)}, placementUnits: 2})
		shape, err = doc.OccurrenceStrokeShape(ctx, o)
		if err != nil || !slices.Equal(shape.Dashes, []float32{6, 6}) {
			t.Fatalf("外层单个虚线间隔: %v / %v", shape.Dashes, err)
		}
		o.Edits = append(o.Edits, InstanceEdit{DashPattern: []any{}, placementUnits: 1})
		shape, err = doc.OccurrenceStrokeShape(ctx, o)
		if err != nil || len(shape.Dashes) != 0 {
			t.Fatalf("覆盖为实线: %v / %v", shape.Dashes, err)
		}
		return next()
	})
	if err != nil || !found {
		t.Fatalf("原稿实例的虚线覆盖未能展开: %v", err)
	}
}

func TestDashPatternChecksExpandedIntervalBudget(t *testing.T) {
	pattern := make([]float32, 32769)
	pattern[0] = 1
	if _, err := normalizeDashPattern(pattern); err == nil {
		t.Fatal("奇数间隔复制后超出原生绘图上限")
	}
	for _, value := range []any{"2", float32(-1)} {
		if _, err := scaledDashPattern([]any{value}, 1); err == nil {
			t.Fatalf("接受了无效间隔 %v", value)
		}
	}
}
