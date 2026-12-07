//go:build gofig_native && cgo

package preview

import (
	"os"
	"testing"

	"github.com/godeps/gofig/codec"
)

// This archive contains 315k source rows; opt into the actual Nuxt acceptance fixture.
func TestNuxtMultiRegionClipAndStoredEndpoint(t *testing.T) {
	if os.Getenv("GOFIG_LARGE_FIXTURE") != "nuxtui" {
		t.Skip("set GOFIG_LARGE_FIXTURE=nuxtui for the real archive")
	}
	doc := openEffectFixture(t, "nuxtui")
	for _, tc := range []struct {
		id    codec.ID
		paths int
		clip  bool
	}{
		{codec.ID{Session: 3740, Local: 114527}, 1, true}, {codec.ID{Session: 1787, Local: 2446}, 1, false},
	} {
		n, ok := doc.Node(tc.id)
		if !ok {
			t.Fatal(tc.id)
		}
		shape, err := doc.StrokeShape(t.Context(), n)
		if err != nil || len(shape.Outlines) != tc.paths || (shape.Clip != nil) != tc.clip {
			t.Fatalf("archive %s: %d stroke outlines, clip %v: %v", tc.id, len(shape.Outlines), shape.Clip != nil, err)
		}
	}
}
