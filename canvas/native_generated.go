package canvas

import (
	"encoding/json/jsontext"
	"fmt"

	figcodec "github.com/godeps/gofig/codec"
	figpreview "github.com/godeps/gofig/preview"
)

type nativeGeneratedChild struct {
	id   figcodec.ID
	slot uint32
}

func (s *nativeSession) generatedExportReader(values []string) (*nativeSession, error) {
	var owners map[figcodec.ID]map[uint32]figcodec.ID
	for _, value := range values {
		id, err := figcodec.ParseID(value)
		if err != nil {
			continue
		}
		slot, ok := s.generatedSlot(id)
		if !ok {
			continue
		}
		if !s.doc.Within(s.page, slot.owner) {
			return nil, fmt.Errorf("Image export layer %q was not found.", value)
		}
		if owners == nil {
			owners = make(map[figcodec.ID]map[uint32]figcodec.ID)
		}
		if owners[slot.owner] == nil {
			owners[slot.owner] = make(map[uint32]figcodec.ID)
		}
		owners[slot.owner][slot.slot] = id
	}
	reader := s
	for owner, slots := range owners {
		node, _ := reader.doc.Node(owner)
		doc, err := reader.currentLayout().ProjectGeneratedExportLayers(s.ctx, node, slots)
		if err != nil {
			return nil, err
		}
		projected := *reader
		projected.doc, projected.layout = doc, nil
		reader = &projected
	}
	return reader, nil
}

type nativeGeneratedSlot struct {
	owner figcodec.ID
	slot  uint32
}

func (s *nativeSession) reserveGeneratedChildren(doc *figcodec.Document, owner figcodec.ID, kind string) error {
	// 槽号是模板字段路径，返回顺序按画布层序（连接线底板在文字下方）。
	var slots []uint32
	switch kind {
	case "STICKY":
		slots = []uint32{1, 2}
	case "SHAPE_WITH_TEXT":
		slots = []uint32{1}
	case "CONNECTOR":
		slots = []uint32{0, 2, 1}
	}
	children := make([]nativeGeneratedChild, 0, len(slots))
	for _, slot := range slots {
		id, err := doc.ReserveGeneratedLayerID()
		if err != nil {
			return err
		}
		children = append(children, nativeGeneratedChild{id: id, slot: slot})
	}
	s.generatedOwners[owner] = children
	return nil
}

func (s *nativeSession) generatedSlot(id figcodec.ID) (nativeGeneratedSlot, bool) {
	slot, ok := s.generatedSlots[id]
	if !ok {
		return slot, false
	}
	if _, physical := s.doc.Node(id); physical {
		return slot, false
	}
	owner, found := s.doc.Node(slot.owner)
	return slot, found && owner.IsGeneratedFrame()
}

func (s *nativeSession) mutateGeneratedSlot(
	id figcodec.ID, slot nativeGeneratedSlot,
	arguments jsontext.Value, apply func(*nativeSession, jsontext.Value) (Reply, error),
) (Reply, error) {
	reader, err := s.generatedReader(slot.owner, map[uint32]figcodec.ID{slot.slot: id})
	if err != nil {
		return Reply{}, err
	}
	reader.generatedTarget = id
	before, err := reader.doc.BeginGeneratedSlotMutation(s.ctx, id)
	if err != nil {
		return Reply{}, err
	}
	reply, err := apply(reader, arguments)
	if err != nil || reader.revision == s.revision {
		return reply, err
	}
	var changed bool
	if err := s.doc.Edit(func(draft *figcodec.Document) error {
		var err error
		changed, err = draft.ApplyGeneratedSlotMutation(s.ctx, slot.owner, slot.slot, reader.doc, before)
		return err
	}); err != nil {
		return Reply{}, err
	}
	if changed {
		s.revision++
	}
	return reply, nil
}

func (s *nativeSession) generatedIDs(owner figcodec.ID) map[uint32]figcodec.ID {
	ids := make(map[uint32]figcodec.ID, len(s.generatedOwners[owner]))
	for _, child := range s.generatedOwners[owner] {
		ids[child.slot] = child.id
	}
	return ids
}

func (s *nativeSession) materializeGeneratedOwner(draft *figcodec.Document, owner figcodec.Node) error {
	view := figpreview.NewLayoutView(draft, s.backend.Renderer)
	return view.MaterializeGeneratedFrame(s.ctx, owner, s.generatedIDs(owner.ID))
}

func (s *nativeSession) generatedReader(owner figcodec.ID, slots map[uint32]figcodec.ID) (*nativeSession, error) {
	node, _ := s.doc.Node(owner)
	doc, err := s.currentLayout().ProjectGeneratedLayers(s.ctx, node, slots)
	if err != nil {
		return nil, err
	}
	reader := *s
	reader.doc, reader.layout = doc, nil
	return &reader, nil
}

func (s *nativeSession) generatedLayerProperties(node figcodec.Node, props map[string]any) error {
	slot, known := s.generatedSlots[node.ID]
	if !known || slot.slot != 0 || node.Kind != "VECTOR" {
		return nil
	}
	owner, exists := s.doc.Node(slot.owner)
	if !exists || owner.Kind != "CONNECTOR" {
		return nil
	}
	// 矢量投影已将圆角写入路径，公开读取仍报告源模板的值。
	frame, err := s.doc.GeneratedFrame(s.ctx, owner.ID)
	if err != nil {
		return err
	}
	if radius, ok := frame.Slots[slot.slot].Authored["cornerRadius"].(float32); ok && radius != 0 {
		props["cornerRadius"] = radius
	}
	return nil
}

func (s *nativeSession) rememberGeneratedChildren(owners map[figcodec.ID][]nativeGeneratedChild) {
	if len(owners) == 0 {
		return
	}
	if s.generatedOwners == nil {
		s.generatedOwners = make(map[figcodec.ID][]nativeGeneratedChild)
		s.generatedSlots = make(map[figcodec.ID]nativeGeneratedSlot)
	}
	for owner, children := range owners {
		s.generatedOwners[owner] = children
		for _, child := range children {
			s.generatedSlots[child.id] = nativeGeneratedSlot{owner: owner, slot: child.slot}
		}
	}
}
