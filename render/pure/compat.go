// Package pure preserves the original pure-Go backend import path.
//
// Deprecated: import github.com/godeps/gofig/render/raster instead.
package pure

import "github.com/godeps/gofig/render/raster"

// Renderer is the original name for the shared software raster backend.
// Deprecated: use raster.Renderer.
type Renderer = raster.Renderer

// TileUpdate is the original name for a replacement tile update.
// Deprecated: use raster.TileUpdate.
type TileUpdate = raster.TileUpdate

// TileSession is the original name for a replacement tile session.
// Deprecated: use raster.TileSession.
type TileSession = raster.TileSession

// ErrUnsupported is the original backend's unsupported-feature error.
// Deprecated: use raster.ErrUnsupported.
var ErrUnsupported = raster.ErrUnsupported

// NewTileSession constructs a raster tile session.
// Deprecated: use raster.NewTileSession.
func NewTileSession(renderer *Renderer, tileSize int) (*TileSession, error) {
	return raster.NewTileSession(renderer, tileSize)
}
