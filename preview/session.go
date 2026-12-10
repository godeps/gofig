package preview

import (
	"context"
	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

// LayoutSession reuses layout state only across proven local authored
// dependency islands. General FIG documents take the ordinary fresh-view
// path. Call serially, and use a fixed renderer throughout the session.
type LayoutSession struct {
	document *figcodec.Document
	renderer *figrender.Renderer
	state    *figcodec.LayoutSourceState
	view     *LayoutView
	last     figcodec.LayoutInvalidation
}

func NewLayoutSession(doc *figcodec.Document, renderer *figrender.Renderer) *LayoutSession {
	return &LayoutSession{document: doc, renderer: renderer}
}

func (s *LayoutSession) Reset() { s.state = nil; s.view = nil; s.last = figcodec.LayoutInvalidation{} }

func (s *LayoutSession) LastInvalidation() figcodec.LayoutInvalidation {
	result := s.last
	result.Dirty = append([]figcodec.ID(nil), result.Dirty...)
	return result
}

func (s *LayoutSession) refresh(ctx context.Context) error {
	state, change, e := s.document.LayoutState(ctx, s.state)
	if e != nil {
		return e
	}
	if s.view == nil || change.FullReset {
		s.view = NewLayoutView(s.document, s.renderer)
	} else {
		// Resolve paint and shared-resource lookups freshly on every revision.
		// The retained maps contain only layout values of unaffected islands.
		s.view.styles = figcodec.NewStyleResolver(s.document)
		for _, id := range change.Dirty {
			delete(s.view.resolved, id)
			delete(s.view.inputs, id)
			delete(s.view.measured, id)
			delete(s.view.placed, id)
			delete(s.view.liveSourceText, id)
		}
	}
	s.state, s.last = state, change
	return nil
}

// SelectionFrame projects current source state, reusing only eligible
// layout islands. It never returns a cached raster or skips source edits.
func (s *LayoutSession) SelectionFrame(ctx context.Context, ids []figcodec.ID, viewport Viewport) (figrender.Frame, error) {
	if e := s.refresh(ctx); e != nil {
		s.Reset()
		return figrender.Frame{}, e
	}
	f, e := s.view.SelectionFrame(ctx, ids, viewport)
	if e != nil {
		s.Reset()
	}
	return f, e
}
