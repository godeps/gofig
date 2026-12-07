package canvas

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"slices"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
	figpreview "github.com/godeps/gofig/preview"
)

func (s *nativeSession) setTextProperties(arguments jsontext.Value) (Reply, error) {
	var input struct {
		ID         string  `json:"id"`
		Horizontal *string `json:"align_horizontal"`
		Vertical   *string `json:"align_vertical"`
		AutoResize *string `json:"auto_resize"`
		Direction  *string `json:"direction"`
		Decoration *string `json:"text_decoration"`
		Case       *string `json:"text_case"`
	}
	if err := readMutationArgs(arguments, &input); err != nil {
		return Reply{}, err
	}
	var id, owner figcodec.ID
	var node figcodec.Node
	var err error
	if strings.Contains(input.ID, "/") {
		owner, err = s.occurrenceOwner(input.ID)
		if err != nil {
			return Reply{}, err
		}
		node, err = s.occurrenceTextNode(owner, input.ID)
	} else {
		id, err = figcodec.ParseID(input.ID)
		if err != nil || !s.canEdit(id) {
			return Reply{}, errors.New("Text formatting must stay within the selected layers.")
		}
		if slot, ok := s.generatedSlot(id); ok {
			return s.mutateGeneratedSlot(id, slot, arguments, (*nativeSession).setTextProperties)
		}
		input.ID = id.String()
		node, _ = s.doc.Node(id)
		if node.Kind == "TEXT" || node.Kind == "TEXT_PATH" {
			node, err = figcodec.NewStyleResolver(s.doc).TextNode(s.ctx, node)
		}
	}
	if err != nil {
		return Reply{}, err
	}
	if node.Kind != "TEXT" && node.Kind != "TEXT_PATH" {
		return Reply{}, errors.New("Formatting requires a text layer.")
	}
	format := node.TextFormat
	updated := make([]string, 0, 6)
	for _, property := range []struct {
		name          string
		next, current *string
		choices       []string
	}{
		{"textAlignHorizontal", input.Horizontal, &format.Horizontal, []string{"LEFT", "CENTER", "RIGHT", "JUSTIFIED"}},
		{"textAlignVertical", input.Vertical, &format.Vertical, []string{"TOP", "CENTER", "BOTTOM"}},
		{"textAutoResize", input.AutoResize, &format.AutoResize, []string{"NONE", "WIDTH_AND_HEIGHT", "HEIGHT", "TRUNCATE"}},
		{"textDirection", input.Direction, &format.Direction, []string{"AUTO", "LTR", "RTL"}},
		{"textDecoration", input.Decoration, &format.Decoration, []string{"NONE", "UNDERLINE", "STRIKETHROUGH"}},
		{"textCase", input.Case, &format.Case, []string{"ORIGINAL", "UPPER", "LOWER", "TITLE"}},
	} {
		if property.next == nil {
			continue
		}
		value := *property.next
		if !slices.Contains(property.choices, value) {
			return Reply{}, fmt.Errorf("Invalid value for %s.", property.name)
		}
		*property.current = value
		updated = append(updated, property.name)
	}
	if input.AutoResize != nil {
		format.Truncate = *input.AutoResize == "TRUNCATE"
		if format.Truncate {
			format.AutoResize = "NONE"
		}
	}
	if format != node.TextFormat {
		if owner != (figcodec.ID{}) {
			change := figcodec.OccurrenceTextFormatChange{
				Horizontal: input.Horizontal, Vertical: input.Vertical, AutoResize: input.AutoResize,
				Direction: input.Direction, Decoration: input.Decoration, Case: input.Case,
			}
			if err := s.setOccurrenceTextFormat(owner, input.ID, change, format); err != nil {
				return Reply{}, err
			}
			return marshalNativeReply(map[string]any{"id": input.ID, "updated": updated})
		}
		apply := func(doc *figcodec.Document) error {
			if err := s.editablePathText(doc, node); err != nil {
				return err
			}
			if err := doc.SetTextFormat(s.ctx, id, format); err != nil {
				return err
			}
			return s.resizeText(doc, id)
		}
		if err := s.doc.EditWithConnectorRouting(s.ctx, s.canEdit, apply); err != nil {
			return Reply{}, err
		}
		s.revision++
	}
	return marshalNativeReply(map[string]any{"id": input.ID, "updated": updated})
}

func (s *nativeSession) applyNativeText(doc *figcodec.Document, id figcodec.ID, content string) (bool, error) {
	before, _ := doc.Node(id)
	if before.Kind == "TEXT_PATH" && before.Text == content {
		return false, nil
	}
	if err := s.editablePathText(doc, before); err != nil {
		return false, err
	}
	changed, err := doc.SetCanvasCharacters(s.ctx, id, content)
	if err != nil || !changed {
		return changed, err
	}
	return true, s.resizeText(doc, id)
}

func (s *nativeSession) resizeText(doc *figcodec.Document, id figcodec.ID) error {
	before, _ := doc.Node(id)
	if !autoSizedText(before.TextFormat) {
		return nil
	}
	view := figpreview.NewLayoutView(doc, s.backend.Renderer)
	node, err := view.ReflowInput(s.ctx, before)
	if err != nil {
		return err
	}

	measured, err := view.MeasureTextSize(s.ctx, node)
	if err != nil {
		return err
	}
	geometry := figcodec.GeometryChange{Height: &measured.Height}
	if node.TextFormat.AutoResize == "WIDTH_AND_HEIGHT" {
		geometry.Width = &measured.Width
	}
	if err := doc.SetDerivedGeometry(s.ctx, id, geometry); err != nil {
		return err
	}
	parent, found := doc.Node(before.Parent)
	if !found || before.LayoutAbsolute || parent.Stack.Direction == "" || parent.Stack.Direction == "NONE" ||
		before.Width == measured.Width && before.Height == measured.Height {
		return nil
	}
	if !s.canEdit(parent.ID) {
		return errors.New("The text edit would reflow outside the selected layers. Select its container.")
	}
	return s.reflowLayout(doc, parent.ID)
}

func autoSizedText(format figcodec.TextFormat) bool {
	return format.AutoResize == "WIDTH_AND_HEIGHT" || format.AutoResize == "HEIGHT"
}

func (s *nativeSession) setText(arguments jsontext.Value) (Reply, error) {
	var input struct {
		ID       string  `json:"id"`
		Text     *string `json:"text"`
		Markdown bool    `json:"markdown"`
	}
	if err := readMutationArgs(arguments, &input); err != nil {
		return Reply{}, errors.New("Text input must be a plain string with a selected layer ID.")
	}
	if strings.Contains(input.ID, "/") {
		if input.Text == nil {
			return Reply{}, errors.New("Instance layer text edits require a string.")
		}
		if input.Markdown {
			return s.setOccurrenceMarkdownText(input.ID, *input.Text)
		}
		return s.setOccurrenceText(input.ID, *input.Text)
	}
	id, err := figcodec.ParseID(input.ID)
	if err != nil || input.Text == nil || !s.canEdit(id) {
		return Reply{}, errors.New("The text edit must stay within the selected layers.")
	}
	if slot, ok := s.generatedSlot(id); ok {
		return s.mutateGeneratedSlot(id, slot, arguments, (*nativeSession).setText)
	}
	if input.Markdown {
		return s.setMarkdownText(id, *input.Text)
	}
	var changed bool
	apply := func(doc *figcodec.Document) error {
		var editErr error
		changed, editErr = s.applyNativeText(doc, id, *input.Text)
		return editErr
	}
	if err := s.doc.EditWithConnectorRouting(s.ctx, s.canEdit, apply); err != nil {
		return Reply{}, err
	}
	if changed {
		s.revision++
		s.literalEdit = s.revision == 1 && len(s.selection) == 1 && s.selection[0] == id
	}
	return marshalNativeReply(map[string]string{"id": id.String(), "text": *input.Text})
}

// 字形轮廓仍可在缺字库时查看；重新编辑需要相应的字体。
func (s *nativeSession) editablePathText(doc *figcodec.Document, n figcodec.Node) error {
	if n.Kind != "TEXT_PATH" {
		return nil
	}
	if s.backend.Renderer == nil || !s.backend.Renderer.HasFontFamily(n.FontFamily) {
		return fmt.Errorf("无法加载字体 %s %s", n.FontFamily, n.FontStyle)
	}
	return doc.MaterializePathText(s.ctx, n.ID)
}
