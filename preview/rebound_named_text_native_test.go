//go:build gofig_native && cgo

package preview

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/prepare"
	"github.com/godeps/gofig/render"
)

func TestNuxtPricingTableReflowsChangedTextWithThePlacedFace(t *testing.T) {
	manifest := os.Getenv("GOFIG_TEST_FONT_MANIFEST")
	if manifest == "" {
		t.Skip("设置 GOFIG_TEST_FONT_MANIFEST 验证原稿字体")
	}
	paths, _, err := render.LoadFontManifest(manifest, "DM Sans")
	if err != nil {
		t.Fatal(err)
	}
	r, err := render.NewRenderer(paths)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	doc := openEffectFixture(t, "nuxtui")
	id := codec.ID{Session: 4090, Local: 15159}
	ctx := t.Context()
	v := NewLayoutView(doc, r)
	frame, err := v.SelectionFrame(ctx, []codec.ID{id}, Viewport{Bounds: codec.Bounds{Width: 800, Height: 600}, Width: 80, Height: 60})
	if err != nil {
		t.Fatal(err)
	}
	// All three placements receive new characters, including the nested value "10" -> "SSO".
	want := map[string]string{"SSO": "DMSans-9ptRegular", "Audit logs": "DMSans-9ptRegular", "Team": "DMSans-SemiBold"}
	for _, draw := range frame.Draws {
		if face, ok := want[draw.Characters]; ok && draw.NamedPostScript == face {
			delete(want, draw.Characters)
		}
	}
	if len(want) != 0 {
		t.Fatalf("未按有效命名字体重排的放置文字: %v", want)
	}
	if err := prepare.CheckCompatibilityWithDrawing(ctx, doc, v.CheckInstanceDrawing, id); err != nil {
		t.Fatal(err)
	}
}

// The earlier property cache is measured at 14px (34px for Docs); the outer
// placement explicitly replaces the face and size after supplying that cache.
func TestNuxtStructuralPlacementShapesPropertyAtItsFinalSize(t *testing.T) {
	manifest := os.Getenv("GOFIG_TEST_FONT_MANIFEST")
	if manifest == "" {
		t.Skip("设置 GOFIG_TEST_FONT_MANIFEST 验证原稿字体")
	}
	paths, _, err := render.LoadFontManifest(manifest, "DM Sans")
	if err != nil {
		t.Fatal(err)
	}
	r, err := render.NewRenderer(paths)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	doc := openEffectFixture(t, "nuxtui")
	ctx := t.Context()
	root := codec.ID{Session: 4199, Local: 137459}
	v := NewLayoutView(doc, r)
	b := frameBuilder{doc: doc}
	placeholder := codec.ID{Session: 1703, Local: 1143}
	for _, tc := range []struct {
		field   string
		version uint32
		want    bool
	}{
		{"textExplicitLayoutVersion", 1, true}, {"textExplicitLayoutVersion", 2, false}, {"textBidiVersion", 2, false},
	} {
		got, err := matchesSourceTextVersions(ctx, b.doc, placeholder, map[string]any{tc.field: tc.version})
		if err != nil || got != tc.want {
			t.Fatalf("FormField placeholder %s=%d: match=%v %v", tc.field, tc.version, got, err)
		}
	}
	vars, err := v.styles.Variables(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := vars.Scope(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	complete := errors.New("both labels visited")
	want := map[string]float32{"Docs": 20, "Roadmap": 36}
	err = doc.WalkInstance(ctx, root, func(o codec.InstanceOccurrence, children func() error) error {
		width, target := want[o.Layer.Text]
		if !target || !strings.HasSuffix(o.Path, "/1921:13705") {
			return children()
		}
		source, _, err := doc.TextData(ctx, o.Layer.ID)
		if err != nil {
			return err
		}
		b := frameBuilder{doc: doc, styles: v.styles, layout: v}
		handled, err := b.drawOccurrenceText(ctx, o.Layer, [6]float32{1, 0, 0, 0, 1, 0}, source, defaultTextFills(nil), o, scope, false)
		if err != nil {
			return err
		}
		if !handled || len(b.frame.Draws) != 1 {
			t.Fatalf("placed %s produced %d draws", o.Path, len(b.frame.Draws))
		}
		d := b.frame.Draws[0]
		if d.Op != render.Text || d.Characters != o.Layer.Text || d.FontSize != 8 || d.FontWeight != 500 || d.NamedPostScript != "DMSans-Medium" || d.Width != width || d.Height != 16 {
			t.Fatalf("placed %s final layout: %v %q %g/%d %q %gx%g", o.Path, d.Op, d.Characters, d.FontSize, d.FontWeight, d.NamedPostScript, d.Width, d.Height)
		}
		delete(want, o.Layer.Text)
		if len(want) == 0 {
			return complete
		}
		return children()
	})
	if !errors.Is(err, complete) || len(want) != 0 {
		t.Fatalf("missing true placement %v: %v", want, err)
	}
}
