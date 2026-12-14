package prepare

import (
	"context"
	"errors"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

// The large path defers construction of instance roots. It must preserve
// the same actual-placement checks, not bypass them to admit a large file.
func TestLargeAdmissionRetainsDrawingChecks(t *testing.T) {
	doc := openSceneFixture(t, "gold-preview.fig")
	ctx := t.Context()
	root := figcodec.ID{Local: 1}
	if err := CheckCompatibilityWithOptions(ctx, doc, CompatibilityOptions{Large: true}, root); !errors.Is(err, ErrUnsupported) {
		t.Fatal("large static admission must reject drawing-dependent content", err)
	}
	// Same verified root scheduling as the pre-existing callback path.
	var seen map[figcodec.ID]bool
	for _, large := range []bool{false, true} {
		seen = map[figcodec.ID]bool{}
		err := CheckCompatibilityWithOptions(ctx, doc, CompatibilityOptions{
			Large: large,
			Drawing: func(_ context.Context, id figcodec.ID) error {
				if id == (figcodec.ID{Session: 1, Local: 1167}) {
					t.Fatal("hidden source checked as actual placement")
				}
				if seen[id] {
					t.Fatal("duplicate placement check", id)
				}
				seen[id] = true
				return nil
			},
		}, root)
		if err != nil {
			t.Fatal(large, err)
		}
		for _, id := range []uint32{3491, 3501, 3503, 3517} {
			if !seen[figcodec.ID{Session: 1, Local: id}] {
				t.Fatal("missing actual placement", large, id)
			}
		}
	}
	sentinel := errors.New("drawing failed")
	if err := CheckCompatibilityWithOptions(ctx, doc, CompatibilityOptions{
		Large: true, Drawing: func(context.Context, figcodec.ID) error { return sentinel },
	}, root); !errors.Is(err, sentinel) || !errors.Is(err, ErrUnsupported) {
		t.Fatal("large mode lost drawing failure", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := CheckCompatibilityWithOptions(cancelled, doc, CompatibilityOptions{Large: true}); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation lost", err)
	}
}
