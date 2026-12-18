package codec

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
)

// compactStore contains immutable source summaries. Public Node keeps its
// existing shape; only touched nodes are materialized into the edit overlay.
// Cold groups preserve actual decoded values, not a reduced source schema.
type compactText struct {
	Text                string
	FontFamily          string
	FontPostScript      string
	FontStyle           string
	FontAxes            []FontAxis
	FontFeatures        []FontFeature
	TextFormat          TextFormat
	LineHeight          TextLength
	LetterSpacing       TextLength
	FontSize            float32
	ParagraphSpacing    float32
	ParagraphIndent     float32
	ListSpacing         float32
	DetachedOpticalSize bool
	HasFontAxes         bool
	HangingList         bool
}
type compactSizing struct {
	SizeLimits        SizeLimits
	TargetAspectRatio *AspectRatioTarget
	invalidSizing     string
	boundSizeLimits   uint8
}

// Compact enum-like values are immutable and often identical across
// thousands of source nodes. Keep arbitrary decoded strings (including
// unknown schema enum spellings) rather than assigning a lossy enum code.
type compactEnums struct {
	BooleanOperation, MaskType, BlendMode, StrokeAlign, StrokeJoin, LayoutAlign, HorizontalConstraint, VerticalConstraint string
}
type compactInterner struct {
	stacks map[stackBits]*StackLayout
	enums  map[compactEnums]*compactEnums
	last   *compactEnums
}

func newCompactInterner() *compactInterner {
	return &compactInterner{stacks: make(map[stackBits]*StackLayout), enums: make(map[compactEnums]*compactEnums)}
}
func (i *compactInterner) enumGroup(n *Node) *compactEnums {
	k := compactEnums{BooleanOperation: n.BooleanOperation, MaskType: n.MaskType, BlendMode: n.BlendMode, StrokeAlign: n.StrokeAlign, StrokeJoin: n.StrokeJoin, LayoutAlign: n.LayoutAlign, HorizontalConstraint: n.HorizontalConstraint, VerticalConstraint: n.VerticalConstraint}
	if k == (compactEnums{}) {
		return nil
	}
	if i.last != nil && *i.last == k {
		return i.last
	}
	v := i.enums[k]
	if v == nil {
		// Only the miss must escape. Taking &k here forces a heap
		// allocation even on cache hits in the current Go compiler.
		group := k
		v = &group
		if len(i.enums) < 4096 {
			i.enums[k] = v
		}
	}
	i.last = v
	return v
}

type compactNode struct {
	Kind                     string
	Name                     string
	Position                 string
	Background               *Color
	Arc                      *EllipseArc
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
	HasRadius                bool
	CornerRadiiSet           [4]bool
	IndependentCorners       bool
	IndependentStrokeWeights bool
	layoutGrowSpecified      bool
	LayoutAbsolute           bool
	HasSymbol                bool
	hasVariableBindings      bool
	hasVariableModes         bool
	enums                    *compactEnums
	text                     *compactText
	stack                    *StackLayout
	sizing                   *compactSizing
}

type compactStore struct {
	rows  []compactNode
	pages [][]compactNode // immutable after publication; populated on the first sparse repack
	byID  map[ID]int
}
type stackBits struct {
	Direction, PrimarySize, CounterSize, Justify, Align, AlignContent, Flow, Unsupported string
	Gap, CrossGap                                                                        uint32
	Padding                                                                              [4]uint32
	PaddingSet                                                                           [4]bool
	Wrap, Reverse                                                                        bool
}

func stackKey(s StackLayout) stackBits {
	k := stackBits{Direction: s.Direction, PrimarySize: s.PrimarySize, CounterSize: s.CounterSize, Justify: s.Justify, Align: s.Align, AlignContent: s.AlignContent, Flow: s.Flow, Unsupported: s.unsupportedReflow, Gap: math.Float32bits(s.Gap), CrossGap: math.Float32bits(s.CrossGap), PaddingSet: s.paddingSet, Wrap: s.Wrap, Reverse: s.ReverseZIndex}
	for i, v := range s.Padding {
		k.Padding[i] = math.Float32bits(v)
	}
	return k
}

func newCompactStore(hint int) *compactStore {
	return &compactStore{rows: make([]compactNode, 0, hint), byID: make(map[ID]int, hint)}
}
func (s *compactStore) get(id ID) *compactNode {
	if s == nil {
		return nil
	}
	i, ok := s.byID[id]
	if !ok {
		return nil
	}
	if s.pages != nil {
		return &s.pages[i/compactPageSize][i%compactPageSize]
	}
	return &s.rows[i]
}
func packCompactNode(n *Node, interner *compactInterner) compactNode {
	row := compactNode{
		Kind: n.Kind, enums: interner.enumGroup(n), Name: n.Name,
		Position: n.Position, Background: n.Background, Arc: n.Arc,
		OverrideKey: n.OverrideKey, Children: n.Children, recordIndex: n.recordIndex,
		variableStrokeSides: n.variableStrokeSides, ID: n.ID, PointCount: n.PointCount,
		StarInnerRadius: n.StarInnerRadius, Parent: n.Parent, Width: n.Width,
		Height: n.Height, Opacity: n.Opacity, Radius: n.Radius,
		CornerRadii: n.CornerRadii, CornerSmoothing: n.CornerSmoothing, StrokeWeight: n.StrokeWeight,
		LayoutGrow: n.LayoutGrow, Transform: n.Transform, MainSymbol: n.MainSymbol,
		HasVectorData: n.HasVectorData, HasParent: n.HasParent, Internal: n.Internal,
		Visible: n.Visible, Locked: n.Locked, ClipsContent: n.ClipsContent,
		IsMask: n.IsMask, ComponentSet: n.ComponentSet, ResizeToFit: n.ResizeToFit,
		IsSlotContent: n.IsSlotContent, HasSize: n.HasSize, HasRadius: n.HasRadius,
		CornerRadiiSet: n.CornerRadiiSet, IndependentCorners: n.IndependentCorners, IndependentStrokeWeights: n.IndependentStrokeWeights,
		layoutGrowSpecified: n.layoutGrowSpecified, LayoutAbsolute: n.LayoutAbsolute, HasSymbol: n.HasSymbol,
		hasVariableBindings: n.hasVariableBindings, hasVariableModes: n.hasVariableModes,
	}
	// Empty text state can be represented by nil. Preserve nonzero float bit
	// patterns (including negative zero) and nil versus empty slices.
	tf := n.TextFormat
	hasText := n.Text != "" || n.FontFamily != "" || n.FontPostScript != "" || n.FontStyle != "" || n.FontAxes != nil || n.FontFeatures != nil || tf != (TextFormat{}) || n.LineHeight.Unit != "" || n.LetterSpacing.Unit != "" || math.Float32bits(n.LineHeight.Value) != 0 || math.Float32bits(n.LetterSpacing.Value) != 0 || math.Float32bits(n.FontSize) != 0 || math.Float32bits(n.ParagraphSpacing) != 0 || math.Float32bits(n.ParagraphIndent) != 0 || math.Float32bits(n.ListSpacing) != 0 || n.DetachedOpticalSize || n.HasFontAxes || n.HangingList
	// TextFormat's comparable fields may contain signed zero in decoration.
	if !hasText {
		a := tf.Appearance
		hasText = math.Float32bits(a.Color.R) != 0 || math.Float32bits(a.Color.G) != 0 || math.Float32bits(a.Color.B) != 0 || math.Float32bits(a.Color.A) != 0 || math.Float32bits(a.Thickness.Value) != 0 || math.Float32bits(a.Offset.Value) != 0
	}
	if hasText {
		v := compactText{Text: n.Text, FontFamily: n.FontFamily, FontPostScript: n.FontPostScript, FontStyle: n.FontStyle, FontAxes: n.FontAxes, FontFeatures: n.FontFeatures, TextFormat: n.TextFormat, LineHeight: n.LineHeight, LetterSpacing: n.LetterSpacing, FontSize: n.FontSize, ParagraphSpacing: n.ParagraphSpacing, ParagraphIndent: n.ParagraphIndent, ListSpacing: n.ListSpacing, DetachedOpticalSize: n.DetachedOpticalSize, HasFontAxes: n.HasFontAxes, HangingList: n.HangingList}
		row.text = &v
	}
	key := stackKey(n.Stack)
	if key != (stackBits{}) {
		v := interner.stacks[key]
		if v == nil {
			copy := n.Stack
			v = &copy
			if len(interner.stacks) < 4096 {
				interner.stacks[key] = v
			}
		}
		row.stack = v
	}
	if n.SizeLimits != (SizeLimits{}) || n.TargetAspectRatio != nil || n.invalidSizing != "" || n.boundSizeLimits != 0 {
		v := compactSizing{SizeLimits: n.SizeLimits, TargetAspectRatio: n.TargetAspectRatio, invalidSizing: n.invalidSizing, boundSizeLimits: n.boundSizeLimits}
		row.sizing = &v
	}
	return row
}
func (s *compactStore) add(n *Node, interner *compactInterner) {
	s.appendPacked(packCompactNode(n, interner))
}
func (s *compactStore) appendPacked(row compactNode) {
	s.byID[row.ID] = len(s.rows)
	s.rows = append(s.rows, row)
}
func (n *compactNode) unpack() Node {
	result := Node{
		Kind: n.Kind, Name: n.Name, Position: n.Position,
		Background: n.Background, Arc: n.Arc, OverrideKey: n.OverrideKey,
		Children: n.Children, recordIndex: n.recordIndex, variableStrokeSides: n.variableStrokeSides,
		ID: n.ID, PointCount: n.PointCount, StarInnerRadius: n.StarInnerRadius,
		Parent: n.Parent, Width: n.Width, Height: n.Height,
		Opacity: n.Opacity, Radius: n.Radius, CornerRadii: n.CornerRadii,
		CornerSmoothing: n.CornerSmoothing, StrokeWeight: n.StrokeWeight, LayoutGrow: n.LayoutGrow,
		Transform: n.Transform, MainSymbol: n.MainSymbol, HasVectorData: n.HasVectorData,
		HasParent: n.HasParent, Internal: n.Internal, Visible: n.Visible,
		Locked: n.Locked, ClipsContent: n.ClipsContent, IsMask: n.IsMask,
		ComponentSet: n.ComponentSet, ResizeToFit: n.ResizeToFit, IsSlotContent: n.IsSlotContent,
		HasSize: n.HasSize, HasRadius: n.HasRadius, CornerRadiiSet: n.CornerRadiiSet,
		IndependentCorners: n.IndependentCorners, IndependentStrokeWeights: n.IndependentStrokeWeights, layoutGrowSpecified: n.layoutGrowSpecified,
		LayoutAbsolute: n.LayoutAbsolute, HasSymbol: n.HasSymbol, hasVariableBindings: n.hasVariableBindings,
		hasVariableModes: n.hasVariableModes,
	}
	if e := n.enums; e != nil {
		result.BooleanOperation = e.BooleanOperation
		result.MaskType = e.MaskType
		result.BlendMode = e.BlendMode
		result.StrokeAlign = e.StrokeAlign
		result.StrokeJoin = e.StrokeJoin
		result.LayoutAlign = e.LayoutAlign
		result.HorizontalConstraint = e.HorizontalConstraint
		result.VerticalConstraint = e.VerticalConstraint
	}
	if t := n.text; t != nil {
		result.Text = t.Text
		result.FontFamily = t.FontFamily
		result.FontPostScript = t.FontPostScript
		result.FontStyle = t.FontStyle
		result.FontAxes = t.FontAxes
		result.FontFeatures = t.FontFeatures
		result.TextFormat = t.TextFormat
		result.LineHeight = t.LineHeight
		result.LetterSpacing = t.LetterSpacing
		result.FontSize = t.FontSize
		result.ParagraphSpacing = t.ParagraphSpacing
		result.ParagraphIndent = t.ParagraphIndent
		result.ListSpacing = t.ListSpacing
		result.DetachedOpticalSize = t.DetachedOpticalSize
		result.HasFontAxes = t.HasFontAxes
		result.HangingList = t.HangingList
	}
	if n.stack != nil {
		result.Stack = *n.stack
	}
	if z := n.sizing; z != nil {
		result.SizeLimits = z.SizeLimits
		result.TargetAspectRatio = z.TargetAspectRatio
		result.invalidSizing = z.invalidSizing
		result.boundSizeLimits = z.boundSizeLimits
	}
	return result
}

// nodeRef keeps stable pointers for existing internal edit algorithms.
// A compact entry is materialized only when such an algorithm touches it.
// A public Node read below does not pin the node in the writable overlay.
func (d *Document) nodeRef(id ID) *Node {
	n, ok := d.nodes[id]
	if ok || d.compact == nil {
		return n
	}
	return d.materializeCold(id)
}
func (d *Document) materializeCold(id ID) *Node {
	cold := d.compact.get(id)
	if cold == nil {
		return nil
	}
	value := cloneNodeSummary(cold.unpack())
	d.nodes[id] = &value
	return &value
}
func (d *Document) nodeValue(id ID) (Node, bool) {
	n, ok := d.nodes[id]
	if n != nil {
		return *n, true
	}
	if ok || d.compact == nil {
		return Node{}, false
	}
	c := d.compact.get(id)
	if c == nil {
		return Node{}, false
	}
	return c.unpack(), true
}
func (d *Document) compactRecordIndex(id ID) (int, bool) {
	n, ok := d.nodes[id]
	if n != nil {
		return n.recordIndex, true
	}
	if ok || d.compact == nil {
		return 0, false
	}
	c := d.compact.get(id)
	if c == nil {
		return 0, false
	}
	return c.recordIndex, true
}

// A nil overlay entry masks a deleted immutable source row. Newly created
// nodes need no tombstone, because they have no immutable source row.
func (d *Document) removeNode(id ID) {
	if d.compact != nil && d.compact.get(id) != nil {
		d.nodes[id] = nil
		return
	}
	delete(d.nodes, id)
}

// CompactStats reports representation state, not a process memory reading.
type CompactStats struct {
	Enabled           bool
	LiveNodes         int
	MaterializedNodes int
	ColdRows          int
	OverlayEntries    int
	Tombstones        int
}

func (d *Document) CompactStats() CompactStats {
	result := CompactStats{Enabled: d.compact != nil, LiveNodes: len(d.order)}
	if d.compact != nil {
		result.ColdRows = len(d.compact.byID)
		result.OverlayEntries = len(d.nodes)
	}
	for _, n := range d.nodes {
		if n != nil {
			result.MaterializedNodes++
		} else if result.Enabled {
			result.Tombstones++
		}
	}
	return result
}

// linkCompactHierarchy is the same structural contract as linkHierarchy but
// runs before publication of the immutable source summaries. It avoids
// creating an entire second full editable node graph at Open time.
func (d *Document) linkCompactHierarchy(ctx context.Context) error {
	if len(d.compact.rows) >= parallelNodeThreshold {
		return d.linkCompactIndexedHierarchy(ctx)
	}
	return d.linkCompactHierarchySerial(ctx)
}
func (d *Document) linkCompactHierarchySerial(ctx context.Context) error {
	s := d.compact
	hasRoot := false
	for i := range s.rows {
		if e := ctx.Err(); e != nil {
			return e
		}
		n := &s.rows[i]
		d.hasSlotStorage = d.hasSlotStorage || n.IsSlotContent
		if n.Kind == "DOCUMENT" {
			if hasRoot || n.HasParent {
				return errors.New("FIG 根图层不唯一或存在父级")
			}
			d.root, hasRoot = n.ID, true
		}
		if parent := s.get(n.Parent); n.HasParent && parent != nil && !(parent.Kind == "CANVAS" && n.IsSlotContent) {
			parent.Children = append(parent.Children, n.ID)
		}
	}
	if !hasRoot {
		return errors.New("FIG 画布缺少文档根")
	}
	for i := range s.rows {
		n := &s.rows[i]
		slices.SortStableFunc(n.Children, func(a, b ID) int { return strings.Compare(s.get(a).Position, s.get(b).Position) })
	}
	for _, id := range s.get(d.root).Children {
		if s.get(id).Kind == "CANVAS" {
			d.pages = append(d.pages, id)
		}
	}
	if len(d.pages) == 0 {
		return errors.New("FIG 画布缺少页面")
	}
	checked := make([]uint16, len(d.records))
	path := make([]*compactNode, 0, 32)
	for i := range s.rows {
		if e := ctx.Err(); e != nil {
			return e
		}
		path = path[:0]
		depth := 0
		for n := &s.rows[i]; n != nil; n = s.get(n.Parent) {
			at := n.recordIndex
			if at < 0 || at >= len(checked) {
				return errors.New("FIG source record index out of range")
			}
			state := checked[at]
			if state != 0 {
				if state == 1 {
					return fmt.Errorf("FIG 父级关系出现循环: %s", n.ID)
				}
				depth = int(state) - 1
				break
			}
			checked[at] = 1
			path = append(path, n)
			if len(path) > 256 {
				return errors.New("FIG 图层嵌套超过 256 层")
			}
			if !n.HasParent {
				break
			}
		}
		for _, n := range slices.Backward(path) {
			depth++
			if depth > 256 {
				return errors.New("FIG 图层嵌套超过 256 层")
			}
			checked[n.recordIndex] = uint16(depth + 1)
		}
	}
	return nil
}
