package canvas

import (
	"bytes"
	"math"
	"os"
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestNativeGetJSXStyledVectorProjection(t *testing.T) {
	// A three-edge wire network with a blue region paint, local vertex and
	// segment stroke styles, a stretch brush and a custom miter. The published
	// TypeScript worker exports the following centerline and two base colors.
	data, err := os.ReadFile("testdata/jsx-vector-styles.fig")
	if err != nil {
		t.Fatal(err)
	}
	doc := openMutationFIG(t, data)
	s := nativeSession{ctx: t.Context(), doc: doc, page: doc.Pages()[0]}
	reply := readNativeJSXTest(t, &s, "1:1")
	root, err := parseDesignJSX(reply.JSX)
	if err != nil {
		t.Fatal(err)
	}
	if root.tag != "Vector" || root.props["rounded"] != float64(5) || root.props["cornerSmoothing"] != 0.35 || root.props["bg"] != "#00ff00" {
		t.Fatal(reply.JSX)
	}
	paths := root.props["paths"].([]any)
	if len(paths) != 1 || paths[0].(map[string]any)["data"] != "M0 0L40 0L0 30L0 0Z" || paths[0].(map[string]any)["windingRule"] != "NONZERO" {
		t.Fatalf("unexpected centerline: %v", paths)
	}
	layers := root.props["strokes"].([]any)
	if len(layers) != 2 {
		t.Fatalf("projected strokes: %v", layers)
	}
	for i, want := range [][3]byte{{255, 0, 0}, {64, 128, 191}} {
		row := layers[i].(map[string]any)
		color, err := designColor(row["color"])
		opacity := []float64{1, .6}[i]
		if err != nil || figcodec.RGBKey(color) != want || row["opacity"] != opacity || row["cap"] != "none" || row["join"] != "miter" || row["weight"] != float64(2) || row["align"] != "center" {
			t.Fatalf("stroke %d: %v (%v)", i, row, err)
		}
	}
	warnings := strings.Join(reply.Warnings, " ")
	for _, want := range []string{"miter", "brush", "base color", "region", "vertex"} {
		if !strings.Contains(warnings, want) {
			t.Fatalf("missing %q projection warning: %v", want, reply.Warnings)
		}
	}
	if !bytes.Equal(data, writeMutationFIG(t, &s)) {
		t.Fatal("reading JSX changed the archived vector styles")
	}
	empty, err := figcodec.NewDocument(t.Context(), "Copy")
	if err != nil {
		t.Fatal(err)
	}
	copy := nativeSession{ctx: t.Context(), doc: empty, page: empty.Pages()[0]}
	id := renderNativeJSXTest(t, &copy, reply.JSX)
	copy.doc = writeReopenNativeJSXTest(t, copy.doc)
	got := readNativeJSXTest(t, &copy, id)
	if got.JSX != reply.JSX {
		t.Fatalf("copy changed after reopening:\n%s\n%s", reply.JSX, got.JSX)
	}
}

func TestNativeGetJSXPlacedBrushStroke(t *testing.T) {
	data, err := os.ReadFile("../testdata/fixtures/gold-preview.fig")
	if err != nil {
		t.Fatal(err)
	}
	master, _ := figcodec.ParseID("1:37")
	stroke := map[string]any{"type": "SOLID", "color": map[string]any{"r": float32(1), "g": float32(0), "b": float32(0), "a": float32(1)}, "blendMode": "MULTIPLY"}
	data = queryMetadataFixture(t, data, map[figcodec.ID]map[string]any{master: {"strokePaints": []any{stroke}, "brushType": "STRETCH", "strokeJoin": "MITER", "miterLimit": float32(11)}})
	doc := openMutationFIG(t, data)
	s := nativeSession{ctx: t.Context(), doc: doc, page: doc.Pages()[0]}
	for _, id := range []string{"1:37", "1:3471/1:37"} {
		result := readNativeJSXTest(t, &s, id)
		element, err := parseDesignJSX(result.JSX)
		if err != nil || element.tag != "Vector" || element.props["paths"] == nil || element.props["stroke"] != "#ff0000" {
			t.Fatalf("%s: %s (%v)", id, result.JSX, err)
		}
		if !strings.Contains(strings.Join(result.Warnings, " "), "miter") {
			t.Fatalf("missing occurrence warning: %v", result.Warnings)
		}
	}
	if !bytes.Equal(data, writeMutationFIG(t, &s)) {
		t.Fatal("projection changed the original component")
	}
	bad := queryMetadataFixture(t, data, map[figcodec.ID]map[string]any{master: {"miterLimit": float32(math.NaN())}})
	s.doc = openMutationFIG(t, bad)
	s.layout = nil
	if _, err := s.exportNativeJSX(master); err == nil {
		t.Fatal("invalid nonfinite miter was projected")
	}
}
