package canvas

import (
	"encoding/json/jsontext"
	"errors"
	"slices"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
	figpreview "github.com/godeps/gofig/preview"
)

func (s *nativeSession) modifyLayer(name string, arguments jsontext.Value) (Reply, error) {
	var input struct {
		ID     string  `json:"id"`
		Parent *string `json:"parent_id"`
	}
	if err := readMutationArgs(arguments, &input); err != nil {
		return Reply{}, err
	}
	if strings.Contains(input.ID, "/") {
		return s.modifyOccurrenceLayer(name, input.ID, input.Parent)
	}
	id, err := figcodec.ParseID(input.ID)
	if err != nil || !s.canEdit(id) {
		return Reply{}, errors.New("Changes must stay within the selected layers.")
	}
	node, _ := s.doc.Node(id)
	slot, generated := s.generatedSlot(id)
	var owner figcodec.Node
	if generated {
		if name == "delete_node" {
			return Reply{}, errors.New("in remove: Removing this node is not allowed")
		}
		owner, _ = s.doc.Node(slot.owner)
		if !s.canEdit(owner.ID) || !s.canChangeStructure(owner) {
			return Reply{}, errors.New("Moving a generated layer requires selecting its FigJam host.")
		}
	} else if !node.HasParent || !s.canChangeStructure(node) {
		return Reply{}, errors.New("This layer cannot be structurally edited.")
	}
	var previous = []figcodec.Node{node}
	var parentID figcodec.ID
	result := map[string]string{"id": id.String()}
	switch name {
	case "delete_node":
		if input.Parent != nil {
			return Reply{}, errors.New("Invalid arguments for delete_node.")
		}
		result = map[string]string{"deleted": id.String()}
	case "reparent_node":
		if input.Parent == nil {
			return Reply{}, errors.New("The new parent ID is required.")
		}
		parentID, err = figcodec.ParseID(*input.Parent)
		if err != nil || !s.canEdit(parentID) {
			return Reply{}, errors.New("The new parent must be within the selected layers.")
		}
		parent, _ := s.doc.Node(parentID)
		if parent.IsGeneratedFrame() {
			return Reply{}, errors.New("in appendChild: Cannot move node. New parent is an instance or is inside of an instance")
		}
		if parent.Kind == "INSTANCE" || !s.canChangeStructure(parent) {
			return Reply{}, errors.New("This container cannot accept structural edits.")
		}
		result["parent_id"] = parentID.String()
	default:
		return Reply{}, errors.New("Unknown structural mutation.")
	}
	if err := s.doc.EditWithConnectorRouting(s.ctx, s.canEdit, func(doc *figcodec.Document) error {
		if generated {
			if err := s.materializeGeneratedOwner(doc, owner); err != nil {
				return err
			}
			var found bool
			node, found = doc.Node(id)
			if !found {
				return errors.New("The generated layer was not found in its host.")
			}
			previous[0] = node
		}
		if name == "delete_node" {
			if err := doc.Delete(s.ctx, id); err != nil {
				return err
			}
		} else {
			if err := doc.AppendLayerTo(s.ctx, id, parentID); err != nil {
				return err
			}
			if err := doc.ValidateMutationComponents(s.ctx); err != nil {
				return err
			}
			if parentID != node.Parent {
				current, _ := doc.Node(id)
				previous = append(previous, current)
			}
		}
		return s.reflowStructure(doc, previous)
	}); err != nil {
		return Reply{}, err
	}
	s.selection = slices.DeleteFunc(s.selection, func(target figcodec.ID) bool {
		_, exists := s.doc.Node(target)
		return !exists
	})
	s.revision++
	return marshalNativeReply(result)
}

func (s *nativeSession) modifyOccurrenceLayer(name, path string, parent *string) (Reply, error) {
	owner, err := s.occurrenceOwner(path)
	if err != nil {
		return Reply{}, err
	}
	var destination string
	result := map[string]string{"deleted": path}
	if name == "reparent_node" {
		if parent == nil {
			return Reply{}, errors.New("The new parent ID is required.")
		}
		destination = *parent
		parentOwner, err := s.occurrenceOwner(destination)
		if err != nil || parentOwner != owner {
			return Reply{}, errors.New("The new parent must be in the same selected instance.")
		}
		result = map[string]string{"id": path, "parent_id": destination}
	} else if parent != nil || name != "delete_node" {
		return Reply{}, errors.New("Invalid structural mutation.")
	}
	if slot := s.claimedSlot(path); slot != "" {
		return s.modifyClaimedSlot(slot, path, destination, result)
	}
	var slot, kept string
	err = s.doc.EditWithConnectorRouting(s.ctx, s.canEdit, func(draft *figcodec.Document) error {
		var err error
		slot, kept, err = draft.EditDefaultSlotChild(s.ctx, path, destination)
		if err != nil {
			return err
		}
		return figpreview.NewLayoutView(draft, s.backend.Renderer).CheckInstanceDrawing(s.ctx, owner)
	})
	if err != nil {
		return Reply{}, err
	}
	if s.claimedSlots == nil {
		s.claimedSlots = make(map[string]bool)
	}
	s.claimedSlots[slot] = true
	if kept != "" {
		result["id"] = kept
	}
	s.revision++
	return marshalNativeReply(result)
}

func (s *nativeSession) canChangeStructure(node figcodec.Node) bool {
	for node.HasParent {
		parent, exists := s.doc.Node(node.Parent)
		if !exists || parent.Kind == "INSTANCE" || parent.IsGeneratedFrame() {
			return false
		}
		node = parent
	}
	return true
}

func (s *nativeSession) reflowStructure(doc *figcodec.Document, changes []figcodec.Node) error {
	// 先处理嵌套较深的容器，外层布局才能看到内层最新尺寸。
	slices.SortStableFunc(changes, func(a, b figcodec.Node) int {
		if a.Parent != b.Parent && doc.Within(a.Parent, b.Parent) {
			return 1
		}
		if a.Parent != b.Parent && doc.Within(b.Parent, a.Parent) {
			return -1
		}
		return 0
	})
	for _, child := range changes {
		for parent, exists := doc.Node(child.Parent); exists; parent, exists = doc.Node(child.Parent) {
			// 布尔形状的真实轮廓由编解码器查验及重新生成。
			if !parent.IsFittedGroup() && parent.Kind != "BOOLEAN_OPERATION" {
				break
			}
			if !s.canEdit(parent.ID) {
				return errors.New("The structural edit would refit outside the selected layers. Select the container.")
			}
			if parent.IsFittedGroup() {
				if err := doc.FitMutationGroup(s.ctx, parent.ID); err != nil {
					return err
				}
			}
			child = parent
		}
		if err := s.reflowMutationParent(doc, child, "The structural edit"); err != nil {
			return err
		}
	}
	return nil
}
