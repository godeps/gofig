package canvas

import (
	"errors"

	figcodec "github.com/godeps/gofig/codec"
	figpreview "github.com/godeps/gofig/preview"
)

func (s *nativeSession) setOccurrenceTextFormat(
	owner figcodec.ID, path string, change figcodec.OccurrenceTextFormatChange, want figcodec.TextFormat,
) error {
	err := s.doc.Edit(func(doc *figcodec.Document) error {
		if err := doc.SetOccurrenceContent(s.ctx, path, figcodec.OccurrenceContentChange{Format: &change}); err != nil {
			return err
		}
		view := *s
		view.doc, view.layout = doc, nil
		node, err := view.occurrenceTextNode(owner, path)
		if err != nil {
			return err
		}
		if node.TextFormat != want {
			return errors.New("The instance text formatting did not take effect.")
		}
		if err := view.measureOccurrenceText(path, node); err != nil {
			return err
		}
		return figpreview.NewLayoutView(doc, s.backend.Renderer).CheckInstanceDrawing(s.ctx, owner)
	})
	if err == nil {
		s.revision++
	}
	return err
}

func (s *nativeSession) resizeOccurrenceText(owner figcodec.ID, path string) error {
	node, err := s.occurrenceTextNode(owner, path)
	if err != nil {
		return err
	}
	return s.measureOccurrenceText(path, node)
}

func (s *nativeSession) measureOccurrenceText(path string, node figcodec.Node) error {
	if !autoSizedText(node.TextFormat) {
		return nil
	}
	measured, err := figpreview.MeasureTextSize(s.ctx, s.backend.Renderer, node)
	if err != nil {
		return err
	}
	return s.doc.SetOccurrenceTextSize(s.ctx, path, measured.Width, measured.Height)
}

func (s *nativeSession) occurrenceTextNode(owner figcodec.ID, path string) (figcodec.Node, error) {
	styles := figcodec.NewStyleResolver(s.doc)
	var node figcodec.Node
	done := errors.New("instance text found")
	err := s.doc.WalkInstance(s.ctx, owner, func(layer figcodec.InstanceOccurrence, children func() error) error {
		if layer.Path != path {
			return children()
		}
		node = layer.Layer
		if node.Kind == "TEXT" {
			var err error
			node, err = s.projectOccurrenceText(layer, styles)
			if err != nil {
				return err
			}
		}
		return done
	})
	if errors.Is(err, done) {
		return node, nil
	}
	if err != nil {
		return figcodec.Node{}, err
	}
	return figcodec.Node{}, errNativeOccurrenceNotFound
}

func (s *nativeSession) projectOccurrenceText(
	layer figcodec.InstanceOccurrence, styles *figcodec.StyleResolver,
) (figcodec.Node, error) {
	node, err := styles.TextNode(s.ctx, layer.Layer)
	if err != nil {
		return node, err
	}
	node.Text = layer.OccurrenceCharacters()
	scaleJSXTextMetrics(&node, layer.Scale)
	export := nativeJSXExport{session: s, styles: styles}
	for _, edit := range layer.Edits {
		if edit.IsDerivedRecord() {
			continue
		}
		node.FontFeatures = edit.ApplyFontFeatures(node.FontFeatures)
		if err := export.occurrenceTypography(&node, edit); err != nil {
			return node, err
		}
	}
	return node, nil
}
