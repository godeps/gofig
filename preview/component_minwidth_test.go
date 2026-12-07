package preview

import (
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestPlacedMinWidthLastDeclarationWins(t *testing.T) {
	group := func(rows ...any) map[string]any { return map[string]any{"entries": rows} }
	alias := map[string]any{"variableField": "MIN_WIDTH", "variableData": map[string]any{"dataType": "ALIAS",
		"value": map[string]any{"alias": map[string]any{"guid": map[string]any{"sessionID": uint32(0), "localID": uint32(42)}}}}}
	clear := map[string]any{"variableField": "MIN_WIDTH"}
	bound := figcodec.InstanceEdit{Consumption: group(alias)}
	literal := figcodec.InstanceEdit{Presentation: map[string]any{"minSize": map[string]any{}}}
	bindings, err := occurrenceBindings([]figcodec.InstanceEdit{bound, literal})
	if _, found := bindings["MIN_WIDTH"]; err != nil || found {
		t.Fatalf("尺寸清除应覆盖内层绑定: %v / %v", found, err)
	}
	bindings, err = occurrenceBindings([]figcodec.InstanceEdit{literal, bound})
	if err != nil || bindings["MIN_WIDTH"].data["dataType"] != "ALIAS" {
		t.Fatalf("外层绑定应覆盖内层尺寸清除: %v", err)
	}
	bound.Parameters = group(clear)
	bindings, err = occurrenceBindings([]figcodec.InstanceEdit{bound})
	if entry, found := bindings["MIN_WIDTH"]; err != nil || !found || entry.data != nil {
		t.Fatalf("现代参数应保留明确的绑定清除: %v / %v", found, err)
	}
	bound.Parameters = group(clear, alias)
	if _, err := occurrenceBindings([]figcodec.InstanceEdit{bound}); err == nil {
		t.Fatal("接受了同一消费表里的重复声明")
	}
}

func TestPlacedSizeLimitDeclarationsStayOnTheirRecord(t *testing.T) {
	minY := map[string]any{"variableField": "MIN_HEIGHT"}
	maxY := map[string]any{"variableField": "MAX_HEIGHT"}
	edit := figcodec.InstanceEdit{Consumption: map[string]any{"entries": []any{minY, maxY}}}
	clear := figcodec.InstanceEdit{Presentation: map[string]any{"minSize": map[string]any{}}}
	bindings, err := occurrenceBindings([]figcodec.InstanceEdit{edit, clear})
	_, minBound := bindings["MIN_HEIGHT"]
	_, maxBound := bindings["MAX_HEIGHT"]
	if err != nil || minBound || !maxBound {
		t.Fatalf("最小值覆盖应只清除最小值绑定: %v / %v", bindings, err)
	}
	edit.Parameters = map[string]any{"entries": []any{maxY, maxY}}
	if _, err := occurrenceBindings([]figcodec.InstanceEdit{edit}); err == nil {
		t.Fatal("接受了同一表里的最大高度重复声明")
	}
}

func TestPlacedSizeLimitChangesRequireReflowAtSavedEdge(t *testing.T) {
	before := figcodec.Node{Width: 100, Height: 80, SizeLimits: figcodec.SizeLimits{
		MinHeight: new(float32(40)), MaxWidth: new(float32(100)),
	}}
	for _, tc := range []struct {
		name string
		edit func(*figcodec.SizeLimits)
		want bool
	}{
		{"下限未触及", func(s *figcodec.SizeLimits) { s.MinHeight = new(float32(48)) }, false},
		{"下限超过已存高度", func(s *figcodec.SizeLimits) { s.MinHeight = new(float32(81)) }, true},
		{"上限低于已存宽度", func(s *figcodec.SizeLimits) { s.MaxWidth = new(float32(99)) }, true},
		{"放宽已触及上限", func(s *figcodec.SizeLimits) { s.MaxWidth = new(float32(120)) }, true},
		{"新增有效上限", func(s *figcodec.SizeLimits) { s.MaxHeight = new(float32(120)) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			after := before
			tc.edit(&after.SizeLimits)
			if got := sizeLimitNeedsReflow(before, after, nil); got != tc.want {
				t.Fatalf("需要重排 = %v，预期 %v", got, tc.want)
			}
		})
	}
}
