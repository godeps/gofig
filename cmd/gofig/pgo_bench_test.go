package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// BenchmarkPGOCLI profiles the actual pure CLI dispatcher with synthetic
// held-out workloads. It deliberately excludes private real-world fixtures.
func BenchmarkPGOCLI(b *testing.B) {
	root := os.Getenv("GOFIG_PGO_FIXTURE_DIR")
	if root == "" {
		b.Skip("set GOFIG_PGO_FIXTURE_DIR to generated fixtures")
	}
	for _, n := range []int{10, 1000, 10000, 100000} {
		p := filepath.Join(root, fmt.Sprintf("layers-%d.fig", n))
		if _, e := os.Stat(p); e != nil {
			b.Fatal(e)
		}
	}
	out := filepath.Join(b.TempDir(), "edited.fig")
	workloads := []struct {
		n   int
		cmd string
	}{
		{10, "inspect"}, {10, "query"}, {10, "rename"}, {1000, "query"},
		{1000, "rename"}, {10000, "query"}, {100000, "query"}, {100000, "rename"},
	}
	i := 0
	for b.Loop() {
		w := workloads[i%len(workloads)]
		i++
		input := filepath.Join(root, fmt.Sprintf("layers-%d.fig", w.n))
		args := []string{w.cmd, "--input", input}
		switch w.cmd {
		case "query":
			args = append(args, "--id", "1:1")
		case "rename":
			_ = os.Remove(out)
			args = append(args, "--id", "1:1", "--name", "PGO synthetic", "--output", out)
		}
		if e := run(b.Context(), args, io.Discard, io.Discard); e != nil {
			b.Fatal(e)
		}
	}
}
