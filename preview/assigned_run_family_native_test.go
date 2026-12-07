//go:build gofig_native && cgo

package preview

import (
	"errors"
	"maps"
	"os"
	"slices"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/render"
)

func TestNuxtAssignedLinkSelectsRecordedRangeFace(t *testing.T) {
	manifest := os.Getenv("GOFIG_TEST_FONT_MANIFEST")
	if manifest == "" {
		t.Skip("set GOFIG_TEST_FONT_MANIFEST for the DM Sans range and unavailable family control")
	}
	fonts, _, err := render.LoadFontManifest(manifest, "Noto Sans SC")
	if err != nil {
		t.Fatal(err)
	}
	r, err := render.NewRenderer(fonts)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	doc := openEffectFixture(t, "nuxtui")
	v := NewLayoutView(doc, r)
	ctx := t.Context()
	root, _ := codec.ParseID("3523:11957")
	geometry, err := doc.InstanceGeometry(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	const relative = "3523:9217/1701:65742"
	obsolete := geometry.Derived[relative].TextMetrics
	if err := codec.CheckPlacedFontFace(map[string]any{"family": "Public Sans", "style": "Medium"}, obsolete); err != nil {
		t.Fatal(err)
	}
	n, _ := doc.Node(root)
	vars, err := v.styles.Variables(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := vars.Scope(ctx, n.Parent)
	if err != nil {
		t.Fatal(err)
	}
	selected := errors.New("tested placed link")
	err = doc.WalkInstance(ctx, root, func(o codec.InstanceOccurrence, children func() error) error {
		next, live, err := v.applyOccurrenceVariables(ctx, vars, &o, scope)
		if err != nil {
			return err
		}
		prior := scope
		defer func() { scope = prior }()
		scope = next
		if o.Path != root.String()+"/"+relative {
			return children()
		}
		n := o.Layer
		if o.TextChanged || live || n.Text != "Read docs" || n.Width != 59 || n.Height != 16 {
			t.Fatalf("unexpected placed label %q %gx%g", n.Text, n.Width, n.Height)
		}
		var actual map[string]any
		for _, e := range o.Edits {
			if e.TextMetrics != nil {
				if actual != nil || !e.IsDerivedRecord() {
					t.Fatal("ambiguous assignment geometry")
				}
				actual = e.TextMetrics
			}
		}
		source := o.PropertyTextData
		ranges, styles, err := v.styles.NativeAssignedTextRuns(ctx, n, source, actual, scope, r.HasFontFamily, &o)
		if err != nil {
			return err
		}
		if len(ranges) != 1 || ranges[0] != (codec.TextStyleRange{Start: 0, End: 9, StyleID: 21}) {
			t.Fatalf("original link range changed: %+v", ranges)
		}
		style := styles[21]
		if style.Node.FontFamily != "DM Sans" || style.Weight != 500 || style.Node.FontSize != 12 || style.Node.LineHeight.Pixels(12) != 16 || style.Node.TextFormat.Decoration != "UNDERLINE" {
			t.Fatal("original linked range typography changed")
		}
		glyphs, _, err := doc.DecodePlacedStyledTextDrawing(ctx, n.Text, source, actual)
		if err != nil {
			return err
		}
		if len(glyphs) != 9 || glyphs[0].Y != 12.092 || glyphs[8].X != 53.05078 {
			t.Fatal("wrong geometry for the assigned label")
		}
		checkRejected := func(name string, layer codec.Node, content, metrics map[string]any, available func(string) bool) {
			t.Helper()
			if _, _, err := v.styles.NativeAssignedTextRuns(ctx, layer, content, metrics, scope, available, &o); err == nil {
				t.Errorf("%s unexpectedly reused old geometry", name)
			}
		}
		checkRejected("outer Public Sans record", n, source, obsolete, r.HasFontFamily)
		checkRejected("available bound face", n, source, actual, func(string) bool { return true })
		changed := maps.Clone(source)
		changed["characters"] = "Read more"
		checkRejected("another assignment", n, changed, actual, r.HasFontFamily)
		changed = maps.Clone(actual)
		rows := slices.Clone(actual["glyphs"].([]any))
		last := maps.Clone(rows[8].(map[string]any))
		last["fontSize"] = float32(14)
		rows[8] = last
		changed["glyphs"] = rows
		checkRejected("different glyph size", n, source, changed, r.HasFontFamily)
		changed = maps.Clone(actual)
		delete(changed, "baselines")
		checkRejected("missing baselines", n, source, changed, r.HasFontFamily)
		narrow := n
		narrow.Width = 55
		checkRejected("unproven outer box", narrow, source, actual, r.HasFontFamily)
		b := frameBuilder{doc: doc, styles: v.styles, layout: v, frame: render.Frame{Width: 61, Height: 18, BackgroundARGB: 0xffffffff}}
		if err = b.visitLayer(ctx, n, [6]float32{1, 0, 1, 0, 1, 1}, identityTransform, &o, scope, live, func(*paintMasks) error { return nil }); err != nil {
			return err
		}
		if len(b.frame.Draws) < 9 {
			t.Fatalf("missing link ink or decoration: %d draws", len(b.frame.Draws))
		}
		if _, err = r.PNG(ctx, b.frame); err != nil {
			return err
		}
		return selected
	})
	if !errors.Is(err, selected) {
		t.Fatalf("link selection failed: %v", err)
	}
	if err := v.CheckInstanceDrawing(ctx, root); err != nil {
		t.Fatalf("complete source Header: %v", err)
	}
}
