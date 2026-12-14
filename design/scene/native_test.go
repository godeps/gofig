//go:build gofig_native && cgo

package scene_test

import (
	"bytes"
	"github.com/godeps/gofig/design/scene"
	"github.com/godeps/gofig/render"
	"path/filepath"
	"testing"
)

func TestDirectSceneSkiaPixelParity(t *testing.T) {
	d, id, v := sample(t)
	font, e := filepath.Abs("../../testdata/fonts/InterVariable.ttf")
	if e != nil {
		t.Fatal(e)
	}
	r, e := render.NewRenderer([]string{font})
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	s, e := scene.Project(t.Context(), d, id, v)
	if e != nil {
		t.Fatal(e)
	}
	f, e := reference(t.Context(), d, id, v, r)
	if e != nil {
		t.Fatal(e)
	}
	a, e := r.PNG(t.Context(), s.Frame)
	if e != nil {
		t.Fatal(e)
	}
	b, e := r.PNG(t.Context(), f)
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("Skia direct and FIG projection differ")
	}
}
