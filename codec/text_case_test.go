package codec

import "testing"

func TestTextCaseMatchesSceneGraph(t *testing.T) {
	for _, tc := range []struct{ mode, source, shown string }{
		{"ORIGINAL", "Straße ΟΣ", "Straße ΟΣ"},
		{"UPPER", "Straße ﬃ þ", "STRASSE FFI Þ"},
		{"LOWER", "ΟΣ Straße İ", "ος straße i\u0307"},
		{"TITLE", "42ABC sTRASSE d'été A\u0301BC", "42abc Strasse D'Été A\u0301bc"},
		{"TITLE", "𐐨WORD–ßA", "𐐀word–SSa"},
	} {
		n := Node{Text: tc.source, TextFormat: TextFormat{Case: tc.mode}}
		if got := n.DisplayText(); got != tc.shown || n.Text != tc.source {
			t.Errorf("%s %q 显示 %q，预期 %q", tc.mode, tc.source, got, tc.shown)
		}
	}
}
