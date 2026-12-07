//go:build gofig_native && cgo

package preview

import (
	"maps"
	"os"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/render"
)

func TestNuxtModeAssignmentsKeepOriginalBadgePens(t *testing.T) {
	manifest := os.Getenv("GOFIG_TEST_FONT_MANIFEST")
	if manifest == "" {
		t.Skip("set GOFIG_TEST_FONT_MANIFEST for the archived badge mode")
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
	ctx := t.Context()
	d := openEffectFixture(t, "nuxtui")
	v := NewLayoutView(d, r)
	vars, err := v.styles.Variables(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		root, literal string
		width         float32
	}{{"3516:8570", "Component Structure", 102}, {"3518:11511", "Prototype", 47}, {"1784:95571", "Light", 25}, {"3523:7768", "◆ State", 39}} {
		t.Run(tc.root, func(t *testing.T) {
			id, _ := codec.ParseID(tc.root)
			root, _ := d.Node(id)
			scope, err := vars.Scope(ctx, root.Parent)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			err = d.WalkInstance(ctx, id, func(o codec.InstanceOccurrence, children func() error) error {
				before := o.Layer
				next, live, err := v.applyOccurrenceVariables(ctx, vars, &o, scope)
				if err != nil {
					return err
				}
				previous := scope
				scope = next
				defer func() { scope = previous }()
				if o.Layer.Kind != "TEXT" || o.Layer.Text != tc.literal {
					return children()
				}
				found = true
				if live || o.Layer.FontFamily != "Public Sans" || o.Layer.FontStyle != "Medium" || o.Layer.Width != tc.width || o.Layer.Height != 12 {
					t.Fatalf("incorrect face or reflow: %q/%q %gx%g live=%v", o.Layer.FontFamily, o.Layer.FontStyle, o.Layer.Width, o.Layer.Height, live)
				}
				request := before
				request.FontFamily = "Public_Sans"
				request.FontPostScript = ""
				changed := o
				changed.PropertyTextData = maps.Clone(o.PropertyTextData)
				changed.PropertyTextData["characters"] = "Replaced"
				if _, ok := v.storedPlacedFamily(ctx, before, request, &changed, scope); ok {
					t.Fatal("reused the cache of a different assignment")
				}
				wide := before
				wide.Width++
				if _, ok := v.storedPlacedFamily(ctx, wide, request, &o, scope); ok {
					t.Fatal("accepted wrong geometry")
				}
				request.FontFamily = "Inter"
				if _, ok := v.storedPlacedFamily(ctx, before, request, &o, scope); ok {
					t.Fatal("reused another mode's archived face")
				}
				return nil
			})
			if err != nil || !found {
				t.Fatalf("missing assigned badge %q: %v", tc.literal, err)
			}
			if err := v.CheckInstanceDrawing(ctx, id); err != nil {
				t.Fatalf("full badge: %v", err)
			}
		})
	}
}

func TestNuxtPlacedSharedItalicUsesItsOwnModeOutlines(t *testing.T) {
	doc := openEffectFixture(t, "nuxtui")
	ctx := t.Context()
	id, _ := codec.ParseID("3523:9301")
	root, _ := doc.Node(id)
	resolver := codec.NewStyleResolver(doc)
	vars, err := resolver.Variables(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := vars.Scope(ctx, root.Parent)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	err = doc.WalkInstance(ctx, id, func(o codec.InstanceOccurrence, children func() error) error {
		n := o.Layer
		if n.ID.String() != "3523:9216" {
			return children()
		}
		found = true
		source, physical, e := doc.TextData(ctx, n.ID)
		if e != nil {
			return e
		}
		for i, edit := range o.Edits {
			ref, ok := edit.Typography["styleIdForText"].(map[string]any)
			if !ok {
				continue
			}
			original, e := resolver.OccurrenceTextStyle(ctx, ref)
			if e != nil {
				return e
			}
			metrics := followingStyleMetrics(o.Edits[i+1:], edit.PlacementUnits())
			got, e := resolver.PlacedTextStyle(ctx, n, original, edit.Typography, scope, source, metrics)
			if e != nil || got.Node.FontFamily != "Public Sans" || got.Node.FontStyle != "Italic" || got.Node.FontSize != 16 || original.Node.FontFamily != "DM Sans" {
				t.Fatalf("wrong effective shared style or source mutation: %q/%q %g, %v", got.Node.FontFamily, got.Node.FontStyle, got.Node.FontSize, e)
			}
			for name, cache := range map[string]map[string]any{"missing": nil, "physical regular": physical} {
				if _, e := resolver.PlacedTextStyle(ctx, n, original, edit.Typography, scope, source, cache); e == nil {
					t.Errorf("%s cache accepted", name)
				}
			}
			changed := maps.Clone(source)
			changed["characters"] = "Different title"
			if _, err := resolver.PlacedTextStyle(ctx, n, original, edit.Typography, scope, changed, metrics); err == nil {
				t.Fatal("accepted different content")
			}
			return nil
		}
		t.Fatal("missing placed shared-style declaration")
		return nil
	})
	if err != nil || !found {
		t.Fatalf("missing placed documentation title: %v", err)
	}
}
