//go:build gofig_native && cgo

package canvas

import (
	"encoding/json/jsontext"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func TestNativeReflowsBoundInstanceTextThroughSaveAndReopen(t *testing.T) {
	font, err := filepath.Abs("../testdata/fonts/InterVariable.ttf")
	if err != nil {
		t.Fatal(err)
	}
	r, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if !r.HasFontFamily("Inter") {
		t.Fatal("the bundled Inter Variable face must resolve the document family Inter")
	}

	input, err := filepath.Abs("../testdata/fixtures/variable-override-precedence.fig")
	if err != nil {
		t.Fatal(err)
	}
	const target = "9:1466"
	backend := Native{Renderer: r, Font: "Inter"}
	open := func(path string) *nativeSession {
		t.Helper()
		session, _, err := backend.Open(t.Context(), Spec{
			InputPath: path, OutputDir: t.TempDir(), SelectionIDs: []string{target}, MaxSteps: 6,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(session.Close)
		return session.(*nativeSession)
	}
	session := open(input)
	check := func(s *nativeSession) {
		t.Helper()
		frame, view, err := s.buildFrame(1024)
		if err != nil || view.Width != 720 || view.Height != 440 {
			t.Fatalf("expected the complete selected page: %+v %v", view, err)
		}
		if !slices.ContainsFunc(frame.Draws, func(draw figrender.Draw) bool {
			return draw.Op == figrender.Text && draw.Characters == "Button-sm" &&
				draw.FontFamily == "Inter" && draw.FontSize == 12
		}) {
			t.Fatal("the effective string variable must be shaped with the placed font")
		}
	}
	check(session)
	before := nativeCall(t, session, Command{Action: "preview"})
	original := componentRecordFields(t, session.doc, target)
	delete(original, "opacity")
	child := componentRecordFields(t, session.doc, "9:1462")
	nativeCall(t, session, Command{Action: "tool", Name: "update_node", Args: jsontext.Value(`{"id":"9:1466","opacity":0.91}`)})
	edited := nativeCall(t, session, Command{Action: "preview"})
	if before.Image.Base64 == edited.Image.Base64 {
		t.Fatal("the reviewed image did not change with the instance opacity")
	}
	result := nativeCall(t, session, Command{Action: "finalize"})
	reopened := open(filepath.Join(session.spec.OutputDir, result.Output.Path))
	check(reopened)
	actual := componentRecordFields(t, reopened.doc, target)
	delete(actual, "opacity")
	if !reflect.DeepEqual(original, actual) || !reflect.DeepEqual(child, componentRecordFields(t, reopened.doc, "9:1462")) {
		t.Fatal("editing opacity changed a component field or the original text overrides")
	}
	id, _ := figcodec.ParseID(target)
	n, _ := reopened.doc.Node(id)
	if n.Opacity != float32(.91) {
		t.Fatal("the edit did not survive reopening")
	}
	if rep := nativeCall(t, reopened, Command{Action: "preview"}); rep.Image.Base64 != edited.Image.Base64 {
		t.Fatal("the reviewed image must survive a full FIG round trip")
	}
	if _, err := os.Stat(filepath.Join(session.spec.OutputDir, result.Preview.Path)); err != nil {
		t.Fatal(err)
	}
}

func TestNativeChecksSmallInputBeforeEditingWithoutFallback(t *testing.T) {
	font, err := filepath.Abs("../testdata/fonts/NotoNaskhArabic-Regular.ttf")
	if err != nil {
		t.Fatal(err)
	}
	r, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	input, err := filepath.Abs("../testdata/fixtures/variable-override-precedence.fig")
	if err != nil {
		t.Fatal(err)
	}
	unavailable := Native{Renderer: r, Font: "Noto Naskh Arabic"}
	session, _, err := unavailable.Open(t.Context(), Spec{InputPath: input, OutputDir: t.TempDir(), SelectionIDs: []string{"9:1466"}, MaxSteps: 2})
	if session != nil || err == nil {
		t.Fatal("a session without its required shaping face was admitted")
	}
}
