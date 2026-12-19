package codec

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/godeps/gofig/codec/kiwi"
)

// ID 是 FIG 文件内的图层标识。
type ID struct {
	Session uint32
	Local   uint32
}

// ParseID 解析文件中的 sessionID:localID。
func ParseID(value string) (ID, error) {
	session, local, found := strings.Cut(value, ":")
	if !found {
		return ID{}, fmt.Errorf("无效的 FIG 图层 ID %q", value)
	}
	s, err := strconv.ParseUint(session, 10, 32)
	if err != nil {
		return ID{}, fmt.Errorf("无效的 FIG 图层 ID %q", value)
	}
	l, err := strconv.ParseUint(local, 10, 32)
	if err != nil {
		return ID{}, fmt.Errorf("无效的 FIG 图层 ID %q", value)
	}
	return ID{Session: uint32(s), Local: uint32(l)}, nil
}

func (id ID) String() string {
	return strconv.FormatUint(uint64(id.Session), 10) + ":" + strconv.FormatUint(uint64(id.Local), 10)
}

// Node 是一条原生 FIG 图层记录的概要。
// Keep pointer-bearing/aligned fields together and compact scalar flags at
// the tail: 960 bytes on the measured 64-bit Go ABI, versus 1032 previously.
// These are in-memory fields, not the serialized Kiwi wire layout.
type Node struct {
	Kind                     string
	BooleanOperation         string
	Name                     string
	Position                 string
	MaskType                 string
	Background               *Color
	SizeLimits               SizeLimits
	TargetAspectRatio        *AspectRatioTarget
	invalidSizing            string
	BlendMode                string
	Arc                      *EllipseArc
	StrokeAlign              string
	StrokeJoin               string
	Stack                    StackLayout
	LayoutAlign              string
	HorizontalConstraint     string
	VerticalConstraint       string
	Text                     string
	FontFamily               string
	FontPostScript           string
	FontStyle                string
	FontAxes                 []FontAxis
	FontFeatures             []FontFeature
	TextFormat               TextFormat
	LineHeight               TextLength
	LetterSpacing            TextLength
	OverrideKey              *ID
	Children                 []ID
	recordIndex              int
	variableStrokeSides      *[4]*float32
	ID                       ID
	PointCount               uint32
	StarInnerRadius          float32
	Parent                   ID
	Width                    float32
	Height                   float32
	Opacity                  float32
	Radius                   float32
	CornerRadii              [4]float32
	CornerSmoothing          float32
	StrokeWeight             float32
	LayoutGrow               float32
	Transform                [6]float32
	FontSize                 float32
	ParagraphSpacing         float32
	ParagraphIndent          float32
	ListSpacing              float32
	MainSymbol               ID
	HasVectorData            bool
	HasParent                bool
	Internal                 bool
	Visible                  bool
	Locked                   bool
	ClipsContent             bool
	IsMask                   bool
	ComponentSet             bool
	ResizeToFit              bool
	IsSlotContent            bool
	HasSize                  bool
	boundSizeLimits          uint8
	HasRadius                bool
	CornerRadiiSet           [4]bool
	IndependentCorners       bool
	IndependentStrokeWeights bool
	layoutGrowSpecified      bool
	LayoutAbsolute           bool
	DetachedOpticalSize      bool
	HasFontAxes              bool
	HangingList              bool
	HasSymbol                bool
	hasVariableBindings      bool
	hasVariableModes         bool
}

// Document 索引一个独立 FIG 画布。每条源记录保留原始编码，供后续原位修改。
type Document struct {
	archive           *Archive
	canvas            *Canvas
	message           *kiwi.Definition
	node              *kiwi.Definition
	records           [][]byte
	blobs             [][]byte
	sourceBlobCount   int
	pagedSource       bool
	nodes             map[ID]*Node
	compact           *compactStore // immutable source summaries, present in compact mode
	sharedNodes       map[ID]*Node  // 事务起点的只读索引，首次写入时复制记录概要。
	order             []ID
	root              ID
	pages             []ID
	edited            bool
	nextLocal         uint32
	assets            map[string][]byte
	dirtyBooleans     map[ID]bool
	connectorIDs      []ID
	routingConnectors bool
	hasSlotStorage    bool

	generatedAppearance map[ID]map[uint32]map[string]any // 会话属性不写入 FIG 源记录。
}

// Compile fast field dispatch only when the decoded canvas is large enough
// to amortize the fixed schema preparation cost.
func decodeCanvasSchema(ctx context.Context, canvas *Canvas) (*kiwi.Schema, error) {
	if len(canvas.Data) >= 1<<20 {
		return kiwi.DecodeIndexedSchema(ctx, canvas.Schema)
	}
	return kiwi.DecodeSchema(ctx, canvas.Schema)
}

// OpenDocument 加载文档目录、图层索引及常见属性。
func OpenDocument(ctx context.Context, archive *Archive) (*Document, error) {
	return openDocument(ctx, archive, storeExpanded)
}

// OpenCompactDocument performs complete semantic decoding and structural
// validation, retaining compact summaries and an initially empty edit overlay.
// It is opt-in; ordinary OpenDocument retains its existing representation.
func OpenCompactDocument(ctx context.Context, archive *Archive) (*Document, error) {
	return openDocument(ctx, archive, storeCompact)
}

// OpenAdaptiveDocument fully validates and decodes all records. It keeps
// large sources compact while avoiding packing overhead on small edits.
// OpenDocument remains available for full-traversal consumers.
func OpenAdaptiveDocument(ctx context.Context, archive *Archive) (*Document, error) {
	return openDocument(ctx, archive, storeAdaptive)
}

type nodeStorage uint8

const (
	storeExpanded nodeStorage = iota
	storeCompact
	storeAdaptive
)

func (mode nodeStorage) compact(count uint32) bool {
	return mode == storeCompact || mode == storeAdaptive && count >= parallelNodeThreshold
}

func decodeDocument(ctx context.Context, archive *Archive, canvas *Canvas, mode nodeStorage, available <-chan int) (*Document, error) {
	schema, err := decodeCanvasSchema(ctx, canvas)
	if err != nil {
		return nil, err
	}
	message, err := schema.Message("Message")
	if err != nil {
		return nil, err
	}
	doc := &Document{archive: archive, canvas: canvas, message: message, nodes: make(map[ID]*Node)}
	var decoder *nodeDecoder
	var interner *compactInterner
	commit := func(raw []byte, node *Node, packed *compactNode, removed bool, err error) error {
		index := len(doc.records)
		doc.records = append(doc.records, raw)
		if err != nil || node == nil {
			return err
		}
		if node.ID.Session == 1 {
			doc.nextLocal = max(doc.nextLocal, node.ID.Local)
		}
		if removed {
			return nil
		}
		if doc.HasNode(node.ID) {
			return fmt.Errorf("FIG 图层 ID 重复: %s", node.ID)
		}
		node.recordIndex = index
		if doc.compact != nil {
			if packed != nil {
				packed.recordIndex = index
				doc.compact.appendPacked(*packed)
			} else {
				doc.compact.add(node, interner)
			}
		} else {
			doc.nodes[node.ID] = node
		}
		doc.order = append(doc.order, node.ID)
		if node.Kind == "CONNECTOR" {
			doc.connectorIDs = append(doc.connectorIDs, node.ID)
		}
		return nil
	}
	defer func() {
		if decoder != nil {
			decoder.close()
		}
	}()
	err = message.ScanRecordArrayProgressive(ctx, canvas.Data, available, "nodeChanges", func(count uint32) {
		hint := min(int(count), max(65536, len(canvas.Data)/64))
		doc.records = make([][]byte, 0, hint)
		doc.order = make([]ID, 0, hint)
		compact := mode.compact(count)
		if compact {
			doc.compact = newCompactStore(hint)
			interner = newCompactInterner()
		} else {
			doc.nodes = make(map[ID]*Node, hint)
		}
		decoder = newNodeDecoder(ctx, count, compact, commit)
	}, func(def *kiwi.Definition, raw []byte, fields []kiwi.EncodedField) error {
		doc.node = def
		if decoder != nil {
			return decoder.enqueue(raw, fields)
		}
		node, removed, err := readNode(ctx, fields)
		return commit(raw, node, nil, removed, err)
	}, func(f *kiwi.Field, raw []byte) error { return doc.readBlobs(ctx, f, raw) })
	if err != nil {
		return nil, err
	}
	if decoder != nil {
		if err := decoder.finish(); err != nil {
			return nil, err
		}
	}
	doc.sourceBlobCount = len(doc.blobs)
	if doc.compact != nil {
		if err := doc.linkCompactHierarchy(ctx); err != nil {
			return nil, err
		}
		return doc, nil
	}
	if err := doc.linkHierarchy(ctx); err != nil {
		return nil, err
	}
	return doc, nil
}

// Root 返回文档根的标识。
func (d *Document) Root() ID {
	return d.root
}

// Pages 返回保存顺序中的页面，包含内部页面。
func (d *Document) Pages() []ID {
	return slices.Clone(d.pages)
}

// NodeCount 返回活动源记录数。
func (d *Document) NodeCount() int {
	return len(d.order)
}

// Nodes 返回文件保存顺序中的活动记录标识。
func (d *Document) Nodes() []ID {
	return slices.Clone(d.order)
}

// Blob 返回只读的 FIG 二进制载荷。索引超出范围时返回 false。
func (d *Document) Blob(index uint32) ([]byte, bool) {
	if uint64(index) >= uint64(len(d.blobs)) {
		return nil, false
	}
	return d.blobs[index], true
}

// CanvasFormat 返回原画布类型、版本和供保真写回使用的压缩 schema。
func (d *Document) CanvasFormat() (Kind, uint32, []byte) {
	return d.canvas.Kind, d.canvas.Version, slices.Clone(d.canvas.schemaDeflated)
}

// VisitFields 读取一条源记录的字段，回调中的字节切片为只读。
func (d *Document) VisitFields(ctx context.Context, id ID, visit func(*kiwi.Field, []byte) error) error {
	index, ok := d.compactRecordIndex(id)
	if !ok {
		return fmt.Errorf("FIG 图层不存在: %s", id)
	}
	return d.node.Visit(ctx, d.records[index], visit)
}

// HasNode tests source node membership without copying its summary.
func (d *Document) HasNode(id ID) bool {
	n, ok := d.nodes[id]
	if ok {
		return n != nil
	}
	return d.compact != nil && d.compact.get(id) != nil
}

// Node 返回指定记录的概要副本。
func (d *Document) Node(id ID) (Node, bool) {
	node, ok := d.nodeValue(id)
	if !ok {
		return Node{}, false
	}
	return cloneNodeSummary(node), true
}
func cloneNodeSummary(view Node) Node {
	view.Children = slices.Clone(view.Children)
	view.FontFeatures = slices.Clone(view.FontFeatures)
	view.FontAxes = slices.Clone(view.FontAxes)
	view.SizeLimits = view.SizeLimits.clone()
	if view.TargetAspectRatio != nil {
		v := *view.TargetAspectRatio
		view.TargetAspectRatio = &v
	}
	if view.Background != nil {
		v := *view.Background
		view.Background = &v
	}
	if view.Arc != nil {
		v := *view.Arc
		view.Arc = &v
	}
	if view.OverrideKey != nil {
		v := *view.OverrideKey
		view.OverrideKey = &v
	}
	if view.variableStrokeSides != nil {
		v := *view.variableStrokeSides
		for i, p := range v {
			if p != nil {
				x := *p
				v[i] = &x
			}
		}
		view.variableStrokeSides = &v
	}
	return view
}

// Within 判断目标是否在图层本身或其已有子树中。
func (d *Document) Within(root, target ID) bool {
	for node := d.nodeRef(target); node != nil; node = d.nodeRef(node.Parent) {
		if node.ID == root {
			return true
		}
		if !node.HasParent {
			return false
		}
	}
	return false
}

// SceneSourceChildren 返回场景可遍历的源子层。实例从组件和插槽声明展开，
// 普通实体子记录保留在原稿中，显式插槽内容框仍交由插槽校验处理。
func (d *Document) SceneSourceChildren(node Node) []ID {
	if node.Kind != "INSTANCE" || !node.HasSymbol {
		return node.Children
	}
	var slots []ID
	for _, id := range node.Children {
		if child := d.nodeRef(id); child != nil && child.IsSlotContent {
			slots = append(slots, id)
		}
	}
	return slots
}

// IsUnprojectedInstanceDescendant 判断记录是否落在实例下未进入场景的实体子树中。
func (d *Document) IsUnprojectedInstanceDescendant(id ID) bool {
	for child := d.nodeRef(id); child != nil && child.HasParent; {
		parent := d.nodeRef(child.Parent)
		if parent != nil && parent.Kind == "INSTANCE" && parent.HasSymbol && !child.IsSlotContent {
			return true
		}
		child = parent
	}
	return false
}

func (d *Document) linkHierarchy(ctx context.Context) error {
	if len(d.order) >= parallelNodeThreshold {
		return d.linkIndexedHierarchy(ctx)
	}
	return d.linkHierarchySerial(ctx)
}
func (d *Document) linkHierarchySerial(ctx context.Context) error {
	hasRoot := false
	for _, id := range d.order {
		if err := ctx.Err(); err != nil {
			return err
		}
		node := d.nodeRef(id)
		d.hasSlotStorage = d.hasSlotStorage || node.IsSlotContent
		if node.Kind == "DOCUMENT" {
			if hasRoot || node.HasParent {
				return errors.New("FIG 根图层不唯一或存在父级")
			}
			d.root, hasRoot = id, true
		}
		if parent := d.nodeRef(node.Parent); node.HasParent && parent != nil && !(parent.Kind == "CANVAS" && node.IsSlotContent) {
			parent.Children = append(parent.Children, id)
		}
	}
	if !hasRoot {
		return errors.New("FIG 画布缺少文档根")
	}
	for _, node := range d.nodes {
		slices.SortStableFunc(node.Children, func(left, right ID) int {
			return strings.Compare(d.nodeRef(left).Position, d.nodeRef(right).Position)
		})
	}
	for _, id := range d.nodeRef(d.root).Children {
		if d.nodeRef(id).Kind == "CANVAS" {
			d.pages = append(d.pages, id)
		}
	}
	if len(d.pages) == 0 {
		return errors.New("FIG 画布缺少页面")
	}
	return d.validateParents(ctx)
}

func (d *Document) validateParents(ctx context.Context) error {
	// Every live node has a unique source record index. Use a compact state
	// array rather than a second large hash map during hierarchy verification.
	checked := make([]uint16, len(d.records))
	path := make([]*Node, 0, 32)
	for _, id := range d.order {
		if err := ctx.Err(); err != nil {
			return err
		}
		path = path[:0]
		depth := 0
		for current := d.nodeRef(id); current != nil; current = d.nodeRef(current.Parent) {
			i := current.recordIndex
			if i < 0 || i >= len(checked) {
				return errors.New("FIG source record index out of range")
			}
			state := checked[i]
			if state != 0 {
				if state == 1 {
					return fmt.Errorf("FIG 父级关系出现循环: %s", current.ID)
				}
				depth = int(state) - 1
				break
			}
			checked[i] = 1
			path = append(path, current)
			if len(path) > 256 {
				return errors.New("FIG 图层嵌套超过 256 层")
			}
			if !current.HasParent {
				break
			}
		}
		for _, node := range slices.Backward(path) {
			depth++
			if depth > 256 {
				return errors.New("FIG 图层嵌套超过 256 层")
			}
			checked[node.recordIndex] = uint16(depth + 1)
		}
	}
	return nil
}

func (doc *Document) readBlobs(ctx context.Context, field *kiwi.Field, raw []byte) error {
	if field.Name != "blobs" {
		return nil
	}
	if doc.blobs != nil {
		return errors.New("FIG 文档的 Blob 数组重复")
	}
	doc.blobs = make([][]byte, 0)
	return field.VisitRecords(ctx, raw, func(def *kiwi.Definition, encoded []byte) error {
		if len(doc.blobs) >= 1_000_000 {
			return kiwi.ErrLimit
		}
		var payload []byte
		if err := def.Visit(ctx, encoded, func(field *kiwi.Field, data []byte) error {
			if field.Name != "bytes" {
				return nil
			}
			var err error
			payload, err = readScalar[[]byte](ctx, field, data)
			return err
		}); err != nil {
			return err
		}
		doc.blobs = append(doc.blobs, payload)
		return nil
	})
}
