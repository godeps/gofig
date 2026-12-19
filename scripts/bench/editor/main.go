// Generate a synthetic FIG and check the edited local copy from Figma.
// The check verifies file contents only. Record editor provenance separately.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"

	fig "github.com/godeps/gofig"
)

func main() {
	if len(os.Args) != 3 {
		panic("usage: editor create|check-input|check-export file.fig")
	}
	ctx := context.Background()
	mode, path := os.Args[1], os.Args[2]
	if mode == "create" {
		if err := create(ctx, path); err != nil {
			panic(err)
		}
		mode = "check-input"
	}
	name := "GoFig Blue"
	if mode == "check-export" {
		name = "Figma Edited"
	} else if mode != "check-input" {
		panic("invalid operation")
	}
	f, err := os.Open(path)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		panic(err)
	}
	doc, err := fig.Open(ctx, f, st.Size())
	if err != nil {
		panic(err)
	}
	if err = check(doc, name); err != nil {
		panic(err)
	}
	fmt.Printf("verified %q and reference geometry in %s\n", name, path)
}

func check(doc *fig.Document, name string) error {
	matches := 0
	for _, id := range doc.Nodes() {
		n, ok := doc.Layer(id)
		if !ok || n.Kind != "FRAME" || n.Name != "GoFig 0.3" || n.Width != 320 || n.Height != 200 {
			continue
		}
		page, ok := doc.Layer(n.Parent)
		if !ok || page.Kind != "CANVAS" || page.Name != "Editor round trip" {
			continue
		}
		edited, reference := false, false
		for _, child := range n.Children {
			layer, ok := doc.Layer(child)
			if !ok || layer.Kind != "RECTANGLE" || !layer.Visible || layer.Height != 80 || layer.Transform[5] != 60 {
				continue
			}
			edited = edited || layer.Name == name && layer.Width == 120 && layer.Transform[2] == 24
			reference = reference || layer.Name == "Amber reference" && layer.Width == 96 && layer.Transform[2] == 184
		}
		if edited && reference {
			matches++
		}
	}
	if matches != 1 {
		return fmt.Errorf("expected one intact frame containing %q and Amber reference, found %d", name, matches)
	}
	return nil
}

func create(ctx context.Context, path string) error {
	d, err := fig.New(ctx, "Editor round trip")
	if err != nil {
		return err
	}
	frame, err := d.AddLayer(ctx, fig.LayerSpec{Parent: d.Pages()[0], Kind: "FRAME", Name: "GoFig 0.3", Bounds: fig.Bounds{Width: 320, Height: 200}, Solid: &fig.Color{R: 1, G: 1, B: 1, A: 1}})
	if err != nil {
		return err
	}
	for _, spec := range []fig.LayerSpec{
		{Parent: frame, Kind: "RECTANGLE", Name: "GoFig Blue", Bounds: fig.Bounds{X: 24, Y: 60, Width: 120, Height: 80}, Solid: &fig.Color{R: .1, G: .4, B: 1, A: 1}},
		{Parent: frame, Kind: "RECTANGLE", Name: "Amber reference", Bounds: fig.Bounds{X: 184, Y: 60, Width: 96, Height: 80}, Solid: &fig.Color{R: 1, G: .6, B: .1, A: 1}},
	} {
		if _, err = d.AddLayer(ctx, spec); err != nil {
			return err
		}
	}
	var buf bytes.Buffer
	if err = d.Write(ctx, &buf); err != nil {
		return err
	}
	reopened, err := fig.Open(ctx, bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		return err
	}
	if err = check(reopened, "GoFig Blue"); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".gofig-editor-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(buf.Bytes())
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	fmt.Printf("input sha256 %x\n", sha256.Sum256(buf.Bytes()))
	return os.Link(tmp.Name(), path)
}
