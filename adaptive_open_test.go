package fig

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestSDKStorageSelectionAndEdit(t *testing.T) {
	for _, name := range []string{"slots", "material3"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			f, err := os.Open(filepath.Join("testdata", "fixtures", name+".fig"))
			if os.IsNotExist(err) && name == "material3" && os.Getenv("GOFIG_TEST_REQUIRE_LARGE_FIXTURES") != "1" {
				t.Skip("optional local fixture")
			}
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			info, err := f.Stat()
			if err != nil {
				t.Fatal(err)
			}
			d, err := Open(ctx, f, info.Size())
			if err != nil {
				t.Fatal(err)
			}
			expanded, err := OpenExpanded(ctx, f, info.Size())
			if err != nil {
				t.Fatal(err)
			}
			if d.CompactStats().Enabled != (name == "material3") || expanded.CompactStats().Enabled || !slices.Equal(d.Pages(), expanded.Pages()) || !slices.Equal(d.Nodes(), expanded.Nodes()) {
				t.Fatal(d.CompactStats(), expanded.CompactStats())
			}
			id := d.Pages()[0]
			if err = d.Edit(func(tx *Document) error { return tx.Rename(ctx, id, "Retained page") }); err != nil {
				t.Fatal(err)
			}
			original, ok := expanded.Layer(id)
			if !ok || original.Name == "Retained page" {
				t.Fatal("source modified")
			}
			changed, err := d.RecompactIfNeeded(ctx, 1)
			if err != nil || changed != (name == "material3") {
				t.Fatal(changed, err)
			}
			var out bytes.Buffer
			if err = d.Write(ctx, &out); err != nil {
				t.Fatal(err)
			}
			reopened, err := OpenExpanded(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()))
			if err != nil {
				t.Fatal(err)
			}
			if page, ok := reopened.Layer(id); !ok || page.Name != "Retained page" || !slices.Equal(d.Nodes(), reopened.Nodes()) {
				t.Fatal("lost edit")
			}
		})
	}
}
