package codec

import (
	"bytes"
	"encoding/base64"
	"os"
	"testing"
)

func TestFigJamGeneratedFrameReadsAuthoredAndDerivedRecords(t *testing.T) {
	html, err := os.ReadFile("../testdata/fixtures/clipboard/figjam-connectors.html")
	if err != nil {
		t.Fatal(err)
	}
	_, html, ok := bytes.Cut(html, []byte("(figma)"))
	payload, _, end := bytes.Cut(html, []byte("(/figma)"))
	if !ok || !end {
		t.Fatal("clipboard payload absent")
	}
	raw, err := base64.StdEncoding.DecodeString(string(payload))
	if err != nil {
		t.Fatal(err)
	}
	archive, err := OpenArchive(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := OpenDocument(t.Context(), archive)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id          uint32
		kind, field string
	}{
		{71, "STICKY", "fillPaints"}, {79, "SHAPE_WITH_TEXT", "fillPaints"}, {86, "CONNECTOR", "strokePaints"}, {90, "CONNECTOR", "strokePaints"},
	} {
		id := ID{Session: 2, Local: tc.id}
		obj, _ := doc.Node(id)
		g, err := doc.GeneratedFrame(t.Context(), id)
		if err != nil || obj.Kind != tc.kind || g == nil || g.Slots[0].Authored[tc.field] == nil || g.Slots[0].Record()["size"] == nil {
			t.Fatalf("%s %s: missing %s: %v %+v", id, tc.kind, tc.field, err, g)
		}
		if _, leaked := g.Slots[0].Record()["guidPath"]; leaked {
			t.Fatal("virtual GUID leaked as real field")
		}
	}
}
