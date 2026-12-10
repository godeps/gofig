package main

import (
	"bytes"
	"encoding/json/v2"
	"io"
	"path/filepath"
	"testing"
)

func TestLookupCLIReportsScopedValidation(t *testing.T) {
	var out bytes.Buffer
	call := func(args ...string) error { out.Reset(); return run(t.Context(), args, &out, io.Discard) }
	for _, format := range []string{"fig", "gofig"} {
		t.Run(format, func(t *testing.T) {
			src := filepath.Join(t.TempDir(), "sample."+format)
			if e := call("create", "--output", src); e != nil {
				t.Fatal(e)
			}
			var created struct {
				PageID string `json:"pageId"`
			}
			if e := json.Unmarshal(out.Bytes(), &created); e != nil {
				t.Fatal(e)
			}
			if e := call("query", "--input", src, "--id", created.PageID); e != nil {
				t.Fatal(e)
			}
			var full struct {
				Nodes []map[string]any `json:"nodes"`
			}
			if e := json.Unmarshal(out.Bytes(), &full); e != nil {
				t.Fatal(e)
			}
			if e := call("lookup", "--input", src, "--id", created.PageID); e != nil {
				t.Fatal(e)
			}
			var selected struct {
				Node  map[string]any `json:"node"`
				Scope string         `json:"validationScope"`
			}
			if e := json.Unmarshal(out.Bytes(), &selected); e != nil {
				t.Fatal(e)
			}
			expected := "fig-structure-and-selected-layer"
			if format == "gofig" {
				expected = "gofig-selected-record"
			}
			if selected.Scope != expected || len(full.Nodes) != 1 || selected.Node["id"] != full.Nodes[0]["id"] || selected.Node["name"] != full.Nodes[0]["name"] {
				t.Fatalf("wrong scope or record: %s", out.String())
			}
		})
	}
}
