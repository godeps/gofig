//go:build gofig_native && cgo

package preview

import (
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/prepare"
)

func TestNativeAdmissionFollowsPublicAndExplicitScopes(t *testing.T) {
	ctx := t.Context()
	var (
		publicLayer = figcodec.ID{Local: 2}
		library     = figcodec.ID{Local: 3}
		missing     = figcodec.ID{Local: 5}
	)
	base := []any{
		occurrenceTestLayer(2, 1, "RECTANGLE", 0, 0, 10, 10, nil),
		occurrenceTestLayer(3, 0, "CANVAS", 0, 0, 0, 0, map[string]any{"internalOnly": true, "visible": false}),
		occurrenceTestLayer(4, 3, "SYMBOL", 0, 0, 10, 10, nil),
		occurrenceTestLayer(5, 4, "INSTANCE", 0, 0, 10, 10, map[string]any{"symbolData": occurrenceTestSymbol(99)}),
	}
	checkCompatible := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("缺主组件的放置应保留在场景中: %v", err)
		}
	}
	doc := occurrenceTestDocument(t, nil, base...)
	if err := prepare.CheckCompatibility(ctx, doc); err != nil {
		t.Fatalf("未引用的内部库存妨碍了公开页: %v", err)
	}
	checkCompatible(prepare.CheckCompatibilityFor(ctx, doc, library))
	checkCompatible(prepare.CheckCompatibilityFor(ctx, doc, missing))

	rows := append(base, occurrenceTestLayer(6, 0, "CANVAS", 0, 0, 0, 0, nil),
		occurrenceTestLayer(7, 6, "INSTANCE", 0, 0, 10, 10, map[string]any{"symbolData": occurrenceTestSymbol(4)}))
	doc = occurrenceTestDocument(t, nil, rows...)
	checkCompatible(prepare.CheckCompatibility(ctx, doc))
	checkCompatible(prepare.CheckCompatibilityFor(ctx, doc, figcodec.ID{Local: 6}))
	if err := prepare.CheckCompatibilityFor(ctx, doc, publicLayer); err != nil {
		t.Fatalf("其他页的实例妨碍了独立选区: %v", err)
	}
}
