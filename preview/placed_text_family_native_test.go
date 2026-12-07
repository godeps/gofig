//go:build gofig_native && cgo

package preview

import (
	"errors"
	"os"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/render"
)

func TestNativePlacedTextVariableUsesProvenStoredBox(t *testing.T) {
	manifest := os.Getenv("GOFIG_TEST_FONT_MANIFEST")
	if manifest == "" {
		t.Skip("set GOFIG_TEST_FONT_MANIFEST for the actual saved DM Sans named instance")
	}
	files, _, err := render.LoadFontManifest(manifest, "Noto Sans SC")
	if err != nil {
		t.Fatal(err)
	}
	r, err := render.NewRenderer(files)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	doc := openEffectFixture(t, "nuxtui")
	view := NewLayoutView(doc, r)
	ctx := t.Context()
	variables, err := view.styles.Variables(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	root, _ := codec.ParseID("3523:11957")
	node, _ := doc.Node(root)
	scope, err := variables.Scope(ctx, node.Parent)
	if err != nil {
		t.Fatal(err)
	}
	b := frameBuilder{doc: doc, styles: view.styles, layout: view, frame: render.Frame{Width: 100, Height: 56, BackgroundARGB: 0xffffffff}}
	const path = "3523:11957/3523:9208/1702:33757"
	selected := errors.New("selected label drawn")
	err = doc.WalkInstance(ctx, root, func(placed codec.InstanceOccurrence, children func() error) error {

		before := placed.Layer
		next, live, err := view.applyOccurrenceVariables(ctx, variables, &placed, scope)
		if err != nil {
			return err
		}
		prior := scope
		defer func() { scope = prior }()
		scope = next
		if placed.Path != path {
			return children()
		}
		if !live || placed.Layer.FontFamily != "DM Sans" || placed.Layer.FontStyle != "Medium" ||
			placed.Layer.Text != "v4.0.0" || placed.Layer.Width != 23 || placed.Layer.Height != 12 {
			t.Fatalf("effective text %q %q/%q %gx%g live=%v", placed.Layer.Text, placed.Layer.FontFamily, placed.Layer.FontStyle, placed.Layer.Width, placed.Layer.Height, live)
		}
		request := before
		request.FontFamily = "Public_Sans"
		negative := func(label string, orig, req codec.Node, occurrence codec.InstanceOccurrence) {
			t.Helper()
			if _, ok := view.storedPlacedFamily(ctx, orig, req, &occurrence, scope); ok {
				t.Errorf("%s reused a placement box", label)
			}
		}
		edited := request
		edited.Text = "v5.1.1"
		negative("changed literal", before, edited, placed)
		edited = request
		edited.FontSize++
		negative("changed size", before, edited, placed)
		edited = request
		edited.Width++
		negative("changed width", before, edited, placed)
		edited = request
		edited.FontStyle = "Bold"
		negative("changed style", before, edited, placed)
		edited = request
		edited.FontFamily = "Roboto"
		negative("available family", before, edited, placed)
		without := placed
		without.Edits = nil
		negative("no placed text geometry", before, request, without)
		without = placed
		without.TextChanged = true
		negative("obsolete assignment", before, request, without)
		if err := b.visitLayer(ctx, placed.Layer, [6]float32{4, 0, 4, 0, 4, 4}, identityTransform, &placed, scope, live, func(*paintMasks) error { return nil }); err != nil {
			return err
		}
		return selected
	})
	if !errors.Is(err, selected) {
		t.Fatalf("label selection failed: %v", err)
	}
	if len(b.frame.Draws) != 1 {
		t.Fatalf("label emitted %d draws", len(b.frame.Draws))
	}
	draw := b.frame.Draws[0]
	if draw.Characters != "v4.0.0" || draw.NamedPostScript != "DMSans-Medium" || draw.FontFamily != "DM Sans" || draw.FontSize != 8 {
		t.Fatalf("current text, named face or size changed: %q %q %q %g", draw.Characters, draw.NamedPostScript, draw.FontFamily, draw.FontSize)
	}
	if _, err := r.PNG(ctx, b.frame); err != nil {
		t.Fatal(err)
	}
}
