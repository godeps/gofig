package canvas

import (
	"errors"
	"strings"
	"unicode/utf8"

	figcodec "github.com/godeps/gofig/codec"
	figpreview "github.com/godeps/gofig/preview"
)

func (s *nativeSession) setOccurrenceMarkdownText(path, markdown string) (Reply, error) {
	owner, err := s.occurrenceOwner(path)
	if err != nil {
		return Reply{}, err
	}
	if len(markdown) > 1<<20 || !utf8.ValidString(markdown) || strings.ContainsRune(markdown, 0) {
		return Reply{}, errors.New("Markdown text is invalid or too long.")
	}
	parse := func(node figcodec.Node) (string, []figcodec.InlineTextRun, []figcodec.InlineTextParagraph) {
		parsed := readNativeMarkdown(markdown, node)
		return parsed.text.String(), parsed.runs, parsed.paragraphs
	}
	var content string
	if err := s.doc.EditWithConnectorRouting(s.ctx, s.canEdit, func(doc *figcodec.Document) error {
		view := figpreview.NewLayoutView(doc, s.backend.Renderer)
		var err error
		content, err = doc.ReplaceOccurrenceInlineText(s.ctx, path, parse,
			func(node figcodec.Node, data map[string]any) (figcodec.Node, error) {
				return view.MeasureOccurrenceInlineText(s.ctx, node, data)
			})
		if err != nil {
			return err
		}
		return figpreview.NewLayoutView(doc, s.backend.Renderer).CheckInstanceDrawing(s.ctx, owner)
	}); err != nil {
		return Reply{}, err
	}
	s.revision++
	s.literalEdit = false
	return marshalNativeReply(map[string]string{"id": path, "text": content})
}
