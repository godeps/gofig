//go:build gofig_native && cgo

package scene_test

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/godeps/gofig/design/scene"
	"github.com/godeps/gofig/render"
)

func TestNativePaintSkiaFIGParity(t *testing.T) {
	d, id, v := paintScene(t)
	font, err := filepath.Abs("../../testdata/fonts/InterVariable.ttf")
	if err != nil {
		t.Fatal(err)
	}
	r, err := render.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	s, err := scene.Project(t.Context(), d, id, v)
	if err != nil {
		t.Fatal(err)
	}
	f, err := reference(t.Context(), d, id, v, r)
	if err != nil {
		t.Fatal(err)
	}
	a, err := r.PNG(t.Context(), s.Frame)
	if err != nil {
		t.Fatal("direct", err)
	}
	b, err := r.PNG(t.Context(), f)
	if err != nil {
		t.Fatal("FIG", err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("Skia direct and FIG paints differ", len(a), len(b))
	}
}
