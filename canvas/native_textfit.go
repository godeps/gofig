package canvas

import (
	"encoding/binary"
	"errors"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
	figpreview "github.com/godeps/gofig/preview"
)

type textGeometry struct {
	Box   figcodec.Bounds
	W, H  float32
	Value string
}

func (s *nativeSession) checkLiteralText(expected string) bool {
	before := s.beforeText
	if before == nil || !s.literalEdit || s.revision != 1 || len(s.assets) != 0 ||
		len(s.selection) != 1 || expected == "" || expected == before.Value {
		return false
	}
	after := s.simpleTextGeometry(s.selection[0])
	return after != nil && after.Value == expected && after.Box == before.Box &&
		after.W <= before.W && after.H <= before.H
}

func (s *nativeSession) simpleTextGeometry(id figcodec.ID) *textGeometry {
	node, found := s.doc.Node(id)
	if !found || node.Kind != "TEXT" || !node.Visible || node.Opacity <= 0 ||
		node.Text == "" || node.ParagraphSpacing != 0 || node.ParagraphIndent != 0 ||
		strings.ContainsAny(node.Text, "\r\n") || !s.plainTextFields(id) {
		return nil
	}
	transform, _ := s.doc.WorldTransform(id)
	if !unitTranslation(transform) {
		return nil
	}
	bounds := figcodec.Bounds{X: transform[2], Y: transform[5], Width: node.Width, Height: node.Height}
	if !s.textInsideFrame(node, bounds) {
		return nil
	}
	width, height, ok := s.backend.Renderer.MeasureText(s.ctx, figpreview.TextDraw(node))
	if !ok || width <= 0 || height <= 0 || width > node.Width || height > node.Height {
		return nil
	}
	return &textGeometry{Box: bounds, W: width, H: height, Value: node.Text}
}

func (s *nativeSession) textInsideFrame(node figcodec.Node, child figcodec.Bounds) bool {
	inFrame := false
	for node.HasParent && node.Parent != s.page {
		parent, found := s.doc.Node(node.Parent)
		if !found || !parent.Visible || parent.Opacity <= 0 {
			return false
		}
		transform, _ := s.doc.WorldTransform(parent.ID)
		if !unitTranslation(transform) {
			return false
		}
		if parent.Kind == "FRAME" {
			inFrame = true
			if child.X < transform[2] || child.Y < transform[5] ||
				child.X+child.Width > transform[2]+parent.Width || child.Y+child.Height > transform[5]+parent.Height {
				return false
			}
		}
		node = parent
	}
	return inFrame
}

func unitTranslation(m [6]float32) bool {
	return m[0] == 1 && m[1] == 0 && m[3] == 0 && m[4] == 1
}

func (s *nativeSession) plainTextFields(id figcodec.ID) bool {
	check := errors.New("not a plain text layer")
	return s.doc.VisitFields(s.ctx, id, func(field *kiwi.Field, raw []byte) error {
		switch field.Name {
		case "textPathData", "vectorData", "letterSpacing", "textTruncation", "textDecoration", "styleIdForText",
			"maxLines", "lineHeight", "textDirection":
			return check
		case "effects", "strokePaints":
			if count, n := binary.Uvarint(raw); n < 1 || count != 0 {
				return check
			}
		case "textAutoResize":
			value, err := field.Scalar(s.ctx, raw)
			mode, known := value.(kiwi.EnumValue)
			if err != nil || !known || mode.Name != "NONE" {
				return check
			}
		case "textData":
			if def := field.RecordDefinition(); def != nil {
				return def.Visit(s.ctx, raw, func(field *kiwi.Field, raw []byte) error {
					switch field.Name {
					case "styleOverrideTable", "characterStyleIDs", "lines":
						if count, n := binary.Uvarint(raw); n < 1 || count != 0 {
							return check
						}
					}
					return nil
				})
			}
			return check
		}
		return nil
	}) == nil
}
