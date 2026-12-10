package main

import (
	"bytes"
	"encoding/json/v2"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/godeps/gofig"
)

func TestAgentBatchTransactions(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	input := filepath.Join(dir, "input.fig")
	output := filepath.Join(dir, "output.fig")
	var out bytes.Buffer
	invoke := func(args ...string) error { out.Reset(); return run(ctx, args, &out, io.Discard) }
	if err := invoke("create", "--output", input); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	name, text := "Container", "Editable"
	width, height, fs := float32(320), float32(100), float32(20)
	batch := operationBatch{SchemaVersion: 1, Operations: []operation{
		{Op: "add", Ref: "frame", Parent: "$page", Kind: "FRAME", Name: &name, Width: &width, Height: &height},
		{Op: "add", Ref: "title", Parent: "$frame", Kind: "TEXT", Text: &text, Width: &width, Height: &height, Font: "Noto Sans SC", FontStyle: "Regular", FontSize: &fs},
		{Op: "set-text", ID: "$title", Text: &name},
	}}
	ops := filepath.Join(dir, "ops.json")
	saveOps := func() {
		t.Helper()
		data, e := json.Marshal(batch)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(ops, data, 0600); e != nil {
			t.Fatal(e)
		}
	}
	saveOps()
	if err := invoke("apply", "--input", input, "--ops", ops, "--output", output, "--dry-run"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("dry run published output")
	}
	if err := invoke("apply", "--input", input, "--ops", ops, "--output", output); err != nil {
		t.Fatal(err)
	}
	var reply struct {
		Refs map[string]string `json:"refs"`
	}
	if err := json.Unmarshal(out.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	raw, e := os.ReadFile(output)
	if e != nil {
		t.Fatal(e)
	}
	doc, e := fig.Open(ctx, bytes.NewReader(raw), int64(len(raw)))
	if e != nil {
		t.Fatal(e)
	}
	id, e := fig.ParseID(reply.Refs["title"])
	if e != nil {
		t.Fatal(e)
	}
	layer, ok := doc.Layer(id)
	if !ok || layer.Text != name || layer.Kind != "TEXT" {
		t.Fatalf("unexpected editable node %+v", layer)
	}
	if err := invoke("query", "--input", output, "--id", id.String()); err != nil || !strings.Contains(out.String(), name) {
		t.Fatalf("query: %v %s", err, out.String())
	}
	if err := invoke("apply", "--input", input, "--ops", ops, "--output", output); err == nil {
		t.Fatal("overwrote output")
	}
	after, e := os.ReadFile(output)
	if e != nil || !bytes.Equal(raw, after) {
		t.Fatal("output changed")
	}
	batch.Operations = append(batch.Operations, operation{Op: "set-text", ID: "$missing", Text: &text})
	saveOps()
	failed := filepath.Join(dir, "failed.fig")
	if err := invoke("apply", "--input", input, "--ops", ops, "--output", failed); err == nil || !strings.Contains(out.String(), "\"operationIndex\":3") {
		t.Fatalf("missing failure: %v %s", err, out.String())
	}
	if _, e := os.Stat(failed); !os.IsNotExist(e) {
		t.Fatal("failed batch published")
	}
	now, e := os.ReadFile(input)
	if e != nil || !bytes.Equal(now, original) {
		t.Fatal("input modified")
	}
	batch.Operations = batch.Operations[:3]
	batch.ExpectedRevision = strings.Repeat("0", 64)
	saveOps()
	if err := invoke("apply", "--input", input, "--ops", ops, "--dry-run"); err == nil || !strings.Contains(out.String(), "revision_conflict") {
		t.Fatalf("expected revision conflict: %v %s", err, out.String())
	}
}
func TestAgentCapabilities(t *testing.T) {
	var out bytes.Buffer
	if err := run(t.Context(), []string{"capabilities"}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "\"formats\":[\"fig\",\"gofig\"]") {
		t.Fatal(out.String())
	}
}
