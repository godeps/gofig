package canvas

import (
	"cmp"
	"errors"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
	figpreview "github.com/godeps/gofig/preview"
)

var errClaimedSlotUnchanged = errors.New("claimed slot is unchanged")

func (s *nativeSession) claimedSlot(path string) string {
	for slot := range s.claimedSlots {
		if path == slot || strings.HasPrefix(path, slot+"/") {
			return slot
		}
	}
	return ""
}

func claimedSlotNode(doc *figcodec.Document, backing figcodec.ID, slot, path string) (figcodec.Node, error) {
	id := backing
	if path != slot {
		relative, found := strings.CutPrefix(path, slot+"/")
		parsed, err := figcodec.ParseID(relative)
		if !found || err != nil || !doc.Within(backing, parsed) || parsed == backing {
			return figcodec.Node{}, errors.New("The layer must belong to the claimed slot.")
		}
		id = parsed
	}
	node, found := doc.Node(id)
	if !found {
		return figcodec.Node{}, errors.New("The claimed slot layer was not found.")
	}
	for layer := node; layer.ID != backing; layer, _ = doc.Node(layer.Parent) {
		if layer.Locked || layer.IsMask || layer.IsFittedGroup() || layer.Kind == "BOOLEAN_OPERATION" ||
			layer.Internal || layer.Kind == "INSTANCE" {
			return figcodec.Node{}, errors.New("This claimed slot layer cannot be edited structurally.")
		}
	}
	return node, nil
}

func (s *nativeSession) editClaimedSlot(slot string, edit func(*figcodec.Document, figcodec.ID, *figcodec.Node) error) error {
	owner, err := s.occurrenceOwner(slot)
	if err != nil {
		return err
	}
	return s.doc.EditWithConnectorRouting(s.ctx, s.canEdit, func(draft *figcodec.Document) error {
		if err := draft.EditClaimedSlot(s.ctx, slot, edit); err != nil {
			return err
		}
		return figpreview.NewLayoutView(draft, s.backend.Renderer).CheckInstanceDrawing(s.ctx, owner)
	})
}

func (s *nativeSession) renderClaimedSlot(input designRenderMutation) (Reply, error) {
	slot := s.claimedSlot(cmp.Or(input.Replace, input.Parent))
	if slot == "" || input.Parent != "" && s.claimedSlot(input.Parent) != slot {
		return Reply{}, errors.New("Rendering into an instance requires a slot claimed in this session.")
	}
	elements, err := input.elements()
	if err != nil {
		return Reply{}, err
	}
	var roots []figcodec.ID
	var warnings []string
	err = s.editClaimedSlot(slot, func(doc *figcodec.Document, backing figcodec.ID, _ *figcodec.Node) error {
		parent, err := claimedSlotNode(doc, backing, slot, cmp.Or(input.Parent, slot))
		if err != nil {
			return err
		}
		var replace *figcodec.Node
		if input.Replace != "" {
			node, err := claimedSlotNode(doc, backing, slot, input.Replace)
			if err != nil {
				return err
			}
			if node.ID == backing || input.Parent != "" && node.Parent != parent.ID {
				return errors.New("The replaced layer must stay within its claimed slot and original parent.")
			}
			replace = &node
			parent, _ = doc.Node(node.Parent)
		}
		roots, warnings, err = s.renderDesignLayers(doc, parent.ID, replace, input, elements, nil)
		if err != nil {
			return err
		}
		if err := s.reflowClaimedParents(doc, backing, parent.ID); err != nil {
			return err
		}
		connectorWarnings, err := s.resolveAuthoredConnectors(doc, elements, roots)
		warnings = append(warnings, connectorWarnings...)
		return err
	})
	if err != nil {
		return Reply{}, err
	}
	s.revision++
	return s.renderDesignReply(roots, warnings, slot+"/")
}

func (s *nativeSession) modifyClaimedSlot(slot, path, destination string, result map[string]string) (Reply, error) {
	if path == slot || destination != "" && s.claimedSlot(destination) != slot {
		return Reply{}, errors.New("The layer and its new parent must be in the same claimed slot.")
	}
	err := s.editClaimedSlot(slot, func(doc *figcodec.Document, backing figcodec.ID, _ *figcodec.Node) error {
		node, err := claimedSlotNode(doc, backing, slot, path)
		if err != nil {
			return err
		}
		if destination == "" {
			if err := doc.Delete(s.ctx, node.ID); err != nil {
				return err
			}
			return s.reflowClaimedParents(doc, backing, node.Parent)
		}
		parent, err := claimedSlotNode(doc, backing, slot, destination)
		if err != nil {
			return err
		}
		if parent.ID == node.Parent {
			return errClaimedSlotUnchanged
		}
		if err := doc.AppendLayerTo(s.ctx, node.ID, parent.ID); err != nil {
			return err
		}
		if err := s.reflowClaimedParents(doc, backing, node.Parent); err != nil {
			return err
		}
		return s.reflowClaimedParents(doc, backing, parent.ID)
	})
	if errors.Is(err, errClaimedSlotUnchanged) {
		return marshalNativeReply(result)
	}
	if err != nil {
		return Reply{}, err
	}
	s.revision++
	return marshalNativeReply(result)
}

func (s *nativeSession) reflowClaimedParents(doc *figcodec.Document, backing, parent figcodec.ID) error {
	view := figpreview.NewLayoutView(doc, s.backend.Renderer)
	for parent != backing {
		node, exists := doc.Node(parent)
		if !exists || !hasNativeStack(node) {
			break
		}
		if err := doc.ReflowInEdit(s.ctx, parent, func(node figcodec.Node) (figcodec.Node, error) {
			return view.ReflowInput(s.ctx, node)
		}); err != nil {
			return err
		}
		parent = node.Parent
	}
	return nil
}

func (s *nativeSession) setClaimedSlotLayout(slot string, input stackMutation) (Reply, error) {
	var spacing float32
	err := s.editClaimedSlot(slot, func(doc *figcodec.Document, backing figcodec.ID, slotLayer *figcodec.Node) error {
		node := *slotLayer
		if input.ID != slot {
			var err error
			node, err = claimedSlotNode(doc, backing, slot, input.ID)
			if err != nil {
				return err
			}
		}
		layout, err := input.apply(node)
		if err != nil {
			return err
		}
		spacing = layout.Gap
		literals := input.literalFields()
		if layout.Equal(node.Stack) && len(literals) == 0 {
			return errClaimedSlotUnchanged
		}
		if input.ID == slot {
			slotLayer.Stack = layout
			return nil
		}
		if err := doc.SetStackLayout(s.ctx, node.ID, layout, literals...); err != nil {
			return err
		}
		return s.reflowClaimedParents(doc, backing, node.ID)
	})
	if err == nil {
		s.revision++
	} else if !errors.Is(err, errClaimedSlotUnchanged) {
		return Reply{}, err
	}
	return marshalNativeReply(map[string]any{"id": input.ID, "spacing": spacing})
}

func (s *nativeSession) setClaimedSlotChildLayout(slot string, input stackChildMutation) (Reply, error) {
	var updated []string
	err := s.editClaimedSlot(slot, func(doc *figcodec.Document, backing figcodec.ID, slotLayer *figcodec.Node) error {
		node, err := claimedSlotNode(doc, backing, slot, input.ID)
		if err != nil {
			return err
		}
		parent := *slotLayer
		if node.Parent != backing {
			parent, _ = doc.Node(node.Parent)
		}
		next, fields, err := input.apply(parent, node)
		if err != nil {
			return err
		}
		updated = fields
		if len(updated) == 0 {
			return errClaimedSlotUnchanged
		}
		if next.TextFormat != node.TextFormat {
			return errors.New("This sizing change requires remeasuring instance text.")
		}
		if next.LayoutAlign != node.LayoutAlign {
			if err := doc.SetStackChildAlign(s.ctx, node.ID, next.LayoutAlign); err != nil {
				return err
			}
		}
		if next.LayoutGrow != node.LayoutGrow || next.LayoutAbsolute != node.LayoutAbsolute {
			if err := doc.SetStackChild(s.ctx, node.ID, &next.LayoutGrow, &next.LayoutAbsolute); err != nil {
				return err
			}
		}
		if !next.Stack.Equal(node.Stack) {
			if err := doc.SetStackSizing(s.ctx, node.ID, next.Stack.PrimarySize, next.Stack.CounterSize); err != nil {
				return err
			}
			return s.reflowClaimedParents(doc, backing, node.ID)
		}
		return s.reflowClaimedParents(doc, backing, node.Parent)
	})
	if err == nil {
		s.revision++
	} else if !errors.Is(err, errClaimedSlotUnchanged) {
		return Reply{}, err
	}
	return marshalNativeReply(map[string]any{"id": input.ID, "updated": updated})
}
