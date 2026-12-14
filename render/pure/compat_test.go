package pure_test

import (
	"errors"
	"testing"

	"github.com/godeps/gofig/render"
	"github.com/godeps/gofig/render/pure"
	"github.com/godeps/gofig/render/raster"
)

func TestCompatibilityAliases(t *testing.T) {
	var backend *raster.Renderer = &pure.Renderer{}
	var old *pure.Renderer = backend
	s, err := pure.NewTileSession(old, 128)
	if err != nil {
		t.Fatal(err)
	}
	update, err := s.Render(t.Context(), render.Frame{Width: 16, Height: 16})
	if err != nil || !update.Full {
		t.Fatalf("initial render: %+v %v", update, err)
	}
	if !errors.Is(pure.ErrUnsupported, raster.ErrUnsupported) {
		t.Fatal("error identity changed")
	}
}
