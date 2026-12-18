package main

import (
	"context"

	"github.com/godeps/gofig/render"
	"github.com/godeps/gofig/render/fontfallback"
	"github.com/godeps/gofig/render/raster"
	"github.com/godeps/gofig/render/skia"
	"github.com/godeps/gofig/render/textshape"
)

// The native path measures layout with its actual loaded fonts. The pure
// path only projects the supported subset and never silently selects native.
func renderWithBackend(ctx context.Context, backend string, fonts []string, shapeText bool, project func(*render.Renderer) (render.Frame, error)) ([]byte, error) {
	if backend == "skia" {
		r, err := skia.NewRenderer(fonts)
		if err != nil {
			return nil, err
		}
		defer r.Close()
		f, err := project(r)
		if err != nil {
			return nil, err
		}
		return r.PNG(ctx, f)
	}
	f, err := project(nil)
	if err != nil {
		return nil, err
	}
	r := &raster.Renderer{PixelSnap: true}
	for _, d := range f.Draws {
		if d.Op == render.Text {
			if shapeText {
				r.Shaping, err = textshape.Open(fonts...)
			} else if len(fonts) > 0 {
				r.Fonts, err = fontfallback.Open(fonts...)
			} else {
				r.Fonts, err = fontfallback.NewDefault()
			}
			if err != nil {
				return nil, err
			}
			break
		}
	}
	return r.PNG(ctx, f)
}

func defaultBackend() string {
	if nativeBuild {
		return "skia"
	}
	return "raster"
}
