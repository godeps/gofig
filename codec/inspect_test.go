package codec

import (
	"reflect"
	"testing"
)

func TestFastPageDirectoryMatchesFullIndex(t *testing.T) {
	for _, name := range []string{"slots", "circle-text", "gold-preview", "variable-override-precedence", "material3"} {
		t.Run(name, func(t *testing.T) {
			a := openFixture(t, name)
			fast, e := InspectPages(t.Context(), a)
			if e != nil {
				t.Fatal(e)
			}
			d, e := OpenDocument(t.Context(), a)
			if e != nil {
				t.Fatal(e)
			}
			expected := []PageSummary{}
			for _, id := range d.Pages() {
				n, _ := d.Node(id)
				expected = append(expected, PageSummary{ID: id.String(), Name: n.Name, Internal: n.Internal, Layers: len(n.Children)})
			}
			if !reflect.DeepEqual(fast, expected) {
				t.Fatalf("fast directory differs: %+v / %+v", fast, expected)
			}
		})
	}
}
