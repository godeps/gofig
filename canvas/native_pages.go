package canvas

import (
	"encoding/json/jsontext"
	"errors"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
	figprepare "github.com/godeps/gofig/prepare"
)

func nativePageTools() []Tool {
	return []Tool{
		nativeTool("list_pages", "List original public pages and pending previews.", nil, map[string]any{"offset": map[string]any{"type": "integer", "minimum": 0}}),
		nativeTool("select_page", "Open a public page for native editing by its original ID.", []string{"id"}, map[string]any{"id": map[string]string{"type": "string"}}),
	}
}

func (s *nativeSession) canBrowsePages() bool {
	return s.paged && len(s.spec.SelectionIDs) == 0
}

// layerReader 为普通文档按稳定 ID 取公共页上的图层。跨页查询只借用页面视图，
// 不切换后续绘制或编辑的页面。大稿和限定选区沿用会话已有的页面边界。
func (s *nativeSession) layerReader(path string) (*nativeSession, figcodec.ID, error) {
	owner, _, occurrence := strings.Cut(path, "/")
	id, err := figcodec.ParseID(owner)
	if err == nil && !s.doc.IsUnprojectedInstanceDescendant(id) {
		if slot, ok := s.generatedSlot(id); !occurrence && ok && s.doc.Within(s.page, slot.owner) {
			reader, err := s.generatedReader(slot.owner, map[uint32]figcodec.ID{slot.slot: id})
			return reader, id, err
		}
		for n, ok := s.doc.Node(id); ok; n, ok = s.doc.Node(n.Parent) {
			if n.Kind == "CANVAS" {
				if n.ID == s.page {
					return s, id, nil
				}
				if !s.paged && len(s.spec.SelectionIDs) == 0 {
					if n.Internal {
						if s.readSources == nil || s.readSourcesRevision != s.revision {
							sources, err := figprepare.ReadableSourceLayers(s.ctx, s.doc)
							if err != nil {
								return nil, figcodec.ID{}, err
							}
							s.readSources, s.readSourcesRevision = sources, s.revision
						}
						if _, reachable := s.readSources[id]; !reachable && id != n.ID {
							break
						}
					}
					reader := *s
					reader.page, reader.layout, reader.dependencyView = n.ID, nil, n.Internal
					return &reader, id, nil
				}
				break
			}
			if !n.HasParent {
				break
			}
		}
	}
	return nil, figcodec.ID{}, errors.New("The requested layer was not found in the available pages.")
}

func isPageCapabilityError(err error) bool {
	return errors.Is(err, figprepare.ErrUnsupported) || errors.Is(err, figprepare.ErrLargeScene)
}

func isPageReadTool(name string) bool {
	switch name {
	case "load_skill", "list_pages", "select_page", "get_selection", "get_node", "get_jsx", "get_palette", "find_nodes", "calc":
		return true
	}
	return false
}

func (s *nativeSession) pageTool(name string, arguments jsontext.Value) (Reply, error) {
	if !s.canBrowsePages() {
		return Reply{}, errors.New("Page navigation is not available in this session.")
	}
	if name == "list_pages" {
		var input struct {
			Offset int `json:"offset"`
		}
		if err := readNativeArgs(arguments, &input); err != nil {
			return Reply{}, err
		}
		if input.Offset < 0 {
			return Reply{}, errors.New("Page offset must be nonnegative.")
		}
		type item struct {
			ID           string `json:"id"`
			Name         string `json:"name"`
			NeedsPreview bool   `json:"needsPreview,omitempty"`
		}
		pages := make([]item, 0, 100)
		total := 0
		for _, id := range s.doc.Pages() {
			n, ok := s.doc.Node(id)
			if !ok || n.Internal {
				continue
			}
			if total >= input.Offset && len(pages) < cap(pages) {
				pages = append(pages, item{id.String(), n.Name, s.pendingReviews[id]})
			}
			total++
		}
		return marshalNativeReply(map[string]any{"currentPage": s.page.String(), "pages": pages, "total": total})
	}
	var input struct {
		ID string `json:"id"`
	}
	if err := readNativeArgs(arguments, &input); err != nil {
		return Reply{}, err
	}
	id, err := figcodec.ParseID(input.ID)
	n, ok := s.doc.Node(id)
	if err != nil || !ok || n.Kind != "CANVAS" || n.Internal || !n.HasParent || n.Parent != s.doc.Root() {
		return Reply{}, errors.New("Select a public page ID from list_pages.")
	}
	if id != s.page || s.pageBlock != nil {
		// Layouts are page-scoped; a large session can visit every component
		// library page without retaining each previously expanded placement.
		s.layout = nil
		err := figprepare.CheckCompatibilityWithDrawing(s.ctx, s.doc, s.currentLayout().CheckInstanceDrawing, id)
		if err != nil && !isPageCapabilityError(err) {
			return Reply{}, err
		}
		s.page, s.pageBlock, s.previewed = id, err, -1
	}
	response := map[string]any{"id": n.ID.String(), "name": n.Name, "readOnly": s.pageBlock != nil}
	if s.pageBlock != nil {
		response["reason"] = s.pageBlock.Error()
	}
	return marshalNativeReply(response)
}
