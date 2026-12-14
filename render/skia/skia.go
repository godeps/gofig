// Package skia is the named entry point for GoFIG's native Skia backend.
// It shares render.Frame with the software raster backend and retains
// render.NewRenderer's availability and font-loading behavior.
package skia

import "github.com/godeps/gofig/render"

// Renderer is GoFIG's existing native renderer.
type Renderer = render.Renderer

// NewRenderer opens the native Skia backend. Builds without the native
// renderer return render.ErrUnavailable.
func NewRenderer(fonts []string) (*Renderer, error) {
	return render.NewRenderer(fonts)
}
