package codec

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/godeps/gofig/codec/kiwi"
	figrender "github.com/godeps/gofig/render"
)

const (
	maxGridCells        = 1 << 16
	gridPlacementBudget = 1 << 20
)

type gridTrack struct {
	id           ID
	position     string
	fixed        float64
	fraction     float64
	hug          bool
	intrinsicMin bool
	minimum      float64
}

type gridAxis struct {
	tracks []gridTrack
	gap    float32
}

type gridItem struct {
	node  *Node
	start [2]int
	span  [2]int
	align [2]float64
	fill  [2]bool
}

type gridPlacement struct {
	node *Node
	StackPlacement
}

type gridPlan struct {
	height     float32
	placements []gridPlacement
}

// CheckGridLayout 用源文件的位置、尺寸及实例缓存核对当前网格。
func (d *Document) CheckGridLayout(ctx context.Context, id ID) error {
	node := d.nodeRef(id)
	if node == nil || node.Stack.Direction != "GRID" {
		return fmt.Errorf("FIG 图层 %s 不是网格容器", id)
	}
	plan, err := d.gridPlacements(ctx, node, nil, d.gridHeightHeld(node))
	if err != nil {
		return err
	}
	if !sameGridCoordinate(plan.height, node.Height) {
		return fmt.Errorf("FIG 网格 %s 保存高度与原生布局不符", id)
	}
	for _, p := range plan.placements {
		// 保存的 FIG 单精度运算在不同轨道上会留下微小误差。
		if !sameGridCoordinate(p.X, p.node.Transform[2]) || !sameGridCoordinate(p.Y, p.node.Transform[5]) ||
			!sameGridCoordinate(p.Width, p.node.Width) || !sameGridCoordinate(p.Height, p.node.Height) {
			return fmt.Errorf("FIG 网格 %s 的图层 %s 保存位置或尺寸与原生布局不符", id, p.node.ID)
		}
		if p.node.Kind == "INSTANCE" && (p.Held[0] || p.Held[1]) {
			if err := d.checkGridInstanceSize(ctx, p.node); err != nil {
				return fmt.Errorf("FIG 网格 %s 的图层 %s: %w", id, p.node.ID, err)
			}
		}
	}
	return nil
}

// 实例的根缓存必须对应同一主组件路径和当前保存的盒子。
func (d *Document) checkGridInstanceSize(ctx context.Context, node *Node) error {
	geometry, err := d.InstanceGeometry(ctx, node.ID)
	if err != nil {
		return err
	}
	if geometry.LayoutSnapshot.Version != 1 || geometry.Scale != 1 {
		return errors.New("网格填充实例的布局缓存版本或缩放未支持")
	}
	root := geometry.Definition.String()
	cache := geometry.Derived[root].Size
	if cache == nil {
		return errors.New("网格填充实例缺少根尺寸缓存")
	}
	size := [2]float32{node.Width, node.Height}
	if authored := geometry.Overrides[root].Size; *cache != size || authored != nil && *authored != size {
		return errors.New("网格填充实例的根尺寸缓存或覆盖与源尺寸不符")
	}
	return nil
}

func sameGridCoordinate(expected, saved float32) bool {
	return math.Abs(float64(expected)-float64(saved)) <= 0.001
}

// measureGrid 与写回和预览共用一套轨道计算，传入的子层已应用当前变量模式。
func (d *Document) measureGrid(ctx context.Context, node Node, children []Node, heldHeight bool) (figrender.Layout, map[ID]StackPlacement, error) {
	views := make(map[ID]*Node, len(children))
	for i := range children {
		views[children[i].ID] = &children[i]
	}
	plan, err := d.gridPlacements(ctx, &node, views, heldHeight)
	if err != nil {
		return figrender.Layout{}, nil, err
	}
	result := make(map[ID]StackPlacement, len(plan.placements))
	for _, p := range plan.placements {
		if p.node.Kind == "INSTANCE" && (p.Held[0] || p.Held[1]) {
			// 源尺寸缓存只能用在原有大小。移动整盒子可继续使用现有组件布局。
			source := d.nodeRef(p.node.ID)
			if err := d.checkGridInstanceSize(ctx, source); err != nil {
				return figrender.Layout{}, nil, fmt.Errorf("FIG 网格 %s 的图层 %s: %w", node.ID, source.ID, err)
			}
			if p.Width != source.Width || p.Height != source.Height {
				return figrender.Layout{}, nil, fmt.Errorf("FIG 网格 %s 的图层 %s 填充尺寸变化需要重算组件布局缓存", node.ID, source.ID)
			}
		}
		result[p.node.ID] = p.StackPlacement
	}
	return figrender.Layout{Width: node.Width, Height: plan.height}, result, nil
}

func (d *Document) gridHeightHeld(node *Node) bool {
	parent := d.nodeRef(node.Parent)
	if parent == nil || node.LayoutAbsolute {
		return false
	}
	switch parent.Stack.Direction {
	case "GRID":
		return node.gridFillAxes()[1]
	case "HORIZONTAL":
		return node.stretchesIn(parent)
	case "VERTICAL":
		return node.LayoutGrow > 0
	default:
		return false
	}
}

func (d *Document) gridPlacements(
	ctx context.Context,
	node *Node,
	views map[ID]*Node,
	heldHeight bool,
) (gridPlan, error) {
	wrap := func(err error) (gridPlan, error) {
		return gridPlan{}, fmt.Errorf("FIG 网格 %s: %w", node.ID, err)
	}
	layout := node.Stack
	hugHeight := isHugSize(layout.CounterSize)
	if node.Kind != "FRAME" && node.Kind != "SYMBOL" || !node.HasSize ||
		!finite(node.Width) || !finite(node.Height) || node.Width < 0 || node.Height < 0 {
		return wrap(errors.New("需要有效的源容器尺寸"))
	}
	if err := node.SizingError(); err != nil {
		return wrap(err)
	}
	if !gridFixedSize(layout.PrimarySize) || (!gridFixedSize(layout.CounterSize) && !hugHeight) || node.SizeLimits != (SizeLimits{}) || layout.Wrap ||
		layout.ReverseZIndex || layout.unsupportedReflow != "" || d.layoutFlow(node) == "RTL" ||
		!gridDefaultStackAlign(layout.Justify) || !gridDefaultStackAlign(layout.Align) {
		return wrap(errors.New("容器的布局选项未支持"))
	}
	for _, padding := range layout.Padding {
		if !finite(padding) || padding < 0 {
			return wrap(errors.New("内边距无效"))
		}
	}
	axes, err := d.readGridAxes(ctx, node)
	if err != nil {
		return wrap(err)
	}
	cols, rows := len(axes[0].tracks), len(axes[1].tracks)
	if cols == 0 || rows == 0 || cols > maxGridCells/rows {
		return wrap(errors.New("显式网格单元格数量无效"))
	}
	indices := gridTrackIndices(axes)
	items := make([]gridItem, 0, min(len(node.Children), cols*rows))
	for _, id := range node.Children {
		child := views[id]
		if child == nil {
			child = d.nodeRef(id)
		}
		if child.LayoutAbsolute {
			if child.HasSize && (!SupportsResizeConstraint(child.HorizontalConstraint) || !SupportsResizeConstraint(child.VerticalConstraint)) {
				return wrap(fmt.Errorf("绝对定位图层 %s 的缩放约束未支持", id))
			}
			if err := child.SizingError(); err != nil {
				return wrap(err)
			}
			continue
		}
		if !child.Visible {
			continue
		}
		item, err := d.readGridItem(ctx, child, indices)
		if err != nil {
			return wrap(fmt.Errorf("子项 %s: %w", id, err))
		}
		items = append(items, item)
	}
	plan, err := measureGridGeometry(ctx, node.Width, node.Height, layout.Padding, hugHeight && !heldHeight, axes, items)
	if err != nil {
		return wrap(err)
	}
	return plan, nil
}

// measureGridGeometry is shared by source-backed FIG and independent grids.
func measureGridGeometry(ctx context.Context, width, initialHeight float32, padding [4]float32, hugHeight bool, axes [2]gridAxis, items []gridItem) (gridPlan, error) {
	cols, rows := len(axes[0].tracks), len(axes[1].tracks)
	if _, _, err := placeGridItems(ctx, items, cols, rows, false); err != nil {
		return gridPlan{}, err
	}
	sizeGridTracks(&axes, items)
	height := initialHeight
	if hugHeight {
		total := float64(padding[0]) + float64(padding[2]) + float64(axes[1].gap)*float64(rows-1)
		for _, track := range axes[1].tracks {
			if track.fraction != 0 {
				return gridPlan{}, errors.New("内容高度的网格不支持份额行")
			}
			total += track.fixed
		}
		height = float32(total)
		if !finite(height) {
			return gridPlan{}, errors.New("网格高度超出范围")
		}
	}
	left, right := padding[3], padding[1]
	top, bottom := padding[0], padding[2]
	columns := axes[0].measure(width, left, right)
	rowBounds := axes[1].measure(height, top, bottom)
	placements := make([]gridPlacement, 0, len(items))
	for _, item := range items {
		x, w := gridCell(columns, item.start[0], item.span[0])
		y, h := gridCell(rowBounds, item.start[1], item.span[1])
		size := [2]float64{float64(item.node.Width), float64(item.node.Height)}
		for axis, span := range [2]float64{w, h} {
			if item.fill[axis] {
				size[axis] = span
			}
		}
		p := gridPlacement{
			node: item.node,
			StackPlacement: StackPlacement{
				Layout: figrender.Layout{
					X:      float32(x + (w-size[0])*item.align[0]),
					Y:      float32(y + (h-size[1])*item.align[1]),
					Width:  float32(size[0]),
					Height: float32(size[1]),
				},
				Held: item.fill,
			},
		}
		if !finite(p.X) || !finite(p.Y) || !finite(p.Width) || !finite(p.Height) {
			return gridPlan{}, fmt.Errorf("子项 %s 的布局坐标超出范围", item.node.ID)
		}
		placements = append(placements, p)
	}
	return gridPlan{height: height, placements: placements}, nil
}

func gridFixedSize(value string) bool {
	return value == "" || value == "FIXED"
}

func gridDefaultStackAlign(value string) bool {
	return value == "" || value == "AUTO" || value == "MIN"
}

func (d *Document) readGridAxes(ctx context.Context, node *Node) ([2]gridAxis, error) {
	var axes [2]gridAxis
	var order, sizing [2]any
	err := d.VisitFields(ctx, node.ID, func(field *kiwi.Field, raw []byte) error {
		switch field.Name {
		case "gridColumnGap", "gridRowGap":
			axis := 0
			if field.Name == "gridRowGap" {
				axis = 1
			}
			gap, err := readScalar[float32](ctx, field, raw)
			if err != nil {
				return err
			}
			if !finite(gap) || gap < 0 {
				return fmt.Errorf("%s 无效", field.Name)
			}
			axes[axis].gap = gap
		case "gridColumns", "gridRows", "gridColumnsSizing", "gridRowsSizing":
			value, err := field.DecodeValue(ctx, raw, 65_536)
			if err != nil {
				return err
			}
			switch field.Name {
			case "gridColumns":
				order[0] = value
			case "gridRows":
				order[1] = value
			case "gridColumnsSizing":
				sizing[0] = value
			case "gridRowsSizing":
				sizing[1] = value
			}
		case "gridAutoTracks":
			mode, err := readEnum(ctx, field, raw)
			if err != nil {
				return err
			}
			if mode != "NONE" {
				return errors.New("自动生成网格轨道未支持")
			}
		case "gridReflowEnabled":
			return errors.New("网格的显式重排模式未支持")
		}
		return nil
	})
	if err != nil {
		return axes, err
	}
	for axis := range axes {
		var err error
		axes[axis].tracks, err = gridTracks(order[axis], sizing[axis])
		if err != nil {
			return axes, err
		}
	}
	return axes, nil
}

func gridTracks(order, sizes any) ([]gridTrack, error) {
	positions, orderOK := gridEntries(order)
	sizings, sizesOK := gridEntries(sizes)
	if !sizesOK || !orderOK || len(positions) == 0 || len(positions) != len(sizings) {
		return nil, errors.New("轨道顺序和尺寸记录不完整")
	}
	byID := make(map[ID]gridTrack, len(sizings))
	for _, entry := range sizings {
		record, _ := entry.(map[string]any)
		id, ok := ComponentPropertyID(record["id"])
		if !ok || id == (ID{}) {
			return nil, errors.New("轨道尺寸缺少 GUID")
		}
		if _, exists := byID[id]; exists {
			return nil, fmt.Errorf("轨道尺寸 GUID %s 重复", id)
		}
		size, _ := record["trackSize"].(map[string]any)
		minType, minValue, minOK := gridTrackSize(size["minSizing"])
		maxType, maxValue, maxOK := gridTrackSize(size["maxSizing"])
		intrinsicMin := minType == "HUG" && minValue == 0 && maxType == "FLEX"
		sameSizing := minType == maxType && minValue == maxValue
		if !minOK || !maxOK || (!sameSizing && !intrinsicMin) {
			return nil, fmt.Errorf("轨道 %s 的最小和最大尺寸规则未支持", id)
		}
		track := gridTrack{id: id, intrinsicMin: intrinsicMin}
		switch maxType {
		case "FIXED":
			track.fixed = float64(minValue)
		case "FLEX":
			if maxValue == 0 {
				return nil, fmt.Errorf("轨道 %s 的份额须为正值", id)
			}
			track.fraction = float64(maxValue)
		case "HUG":
			if minValue != 0 {
				return nil, fmt.Errorf("内容轨道 %s 的尺寸参数未支持", id)
			}
			track.hug = true
		default:
			return nil, fmt.Errorf("轨道 %s 的尺寸类型 %s 未支持", id, minType)
		}
		byID[id] = track
	}
	ordered := make([]gridTrack, 0, len(positions))
	for _, entry := range positions {
		record, _ := entry.(map[string]any)
		id, hasID := ComponentPropertyID(record["id"])
		position, hasPosition := record["position"].(string)
		track, found := byID[id]
		if !hasID || !hasPosition || position == "" || !found {
			return nil, fmt.Errorf("轨道 %s 的顺序记录无效或重复", id)
		}
		delete(byID, id)
		track.position = position
		ordered = append(ordered, track)
	}
	// 与图层的 parentIndex 使用同一种 FIG 顺序键。
	slices.SortFunc(ordered, func(a, b gridTrack) int { return strings.Compare(a.position, b.position) })
	for i := 1; i < len(ordered); i++ {
		if ordered[i-1].position == ordered[i].position {
			return nil, errors.New("轨道顺序键重复")
		}
	}
	return ordered, nil
}

// IsInactiveGridSetting recognizes the original grid parameters parked on a
// placement using a different layout mode. An enabled grid must apply its tracks.
func IsInactiveGridSetting(mode, field string, value any) bool {
	if mode == "GRID" {
		return false
	}
	switch field {
	case "gridRowGap", "gridColumnGap":
		gap, ok := value.(float32)
		return ok && finite(gap) && gap >= 0
	case "gridColumnsSizing", "gridRowsSizing":
		record, ok := value.(map[string]any)
		if !ok {
			return false
		}
		if len(record) == 0 {
			return true
		}
		rows, ok := gridEntries(value)
		return len(record) == 1 && ok && len(rows) == 0
	}
	return false
}

func gridEntries(value any) ([]any, bool) {
	record, _ := value.(map[string]any)
	entries, ok := record["entries"].([]any)
	return entries, ok
}

func gridTrackSize(value any) (string, float32, bool) {
	record, _ := value.(map[string]any)
	kind, hasKind := record["type"].(string)
	number, hasNumber := record["value"].(float32)
	if !hasNumber && kind == "HUG" && record["value"] == nil {
		return kind, 0, true
	}
	return kind, number, hasKind && hasNumber && finite(number) && number >= 0
}

func (n Node) gridFillAxes() [2]bool {
	// 已支持的无 grow 源网格用 STRETCH 填列，Material 的竖向子容器在行高变化时保持固定高度。
	// 显式 grow 控制列；STRETCH 独立控制行。
	if n.LayoutGrow == 0 && !n.layoutGrowSpecified {
		return [2]bool{n.LayoutAlign == "STRETCH", false}
	}
	return [2]bool{n.LayoutGrow == 1, n.LayoutAlign == "STRETCH"}
}

func (d *Document) readGridItem(ctx context.Context, child *Node, indices [2]map[ID]int) (gridItem, error) {
	item := gridItem{node: child, start: [2]int{-1, -1}, span: [2]int{1, 1}, fill: child.gridFillAxes()}
	if !child.HasSize || !finite(child.Width) || !finite(child.Height) || child.Width < 0 || child.Height < 0 ||
		child.Transform[0] != 1 || child.Transform[1] != 0 || child.Transform[3] != 0 || child.Transform[4] != 1 {
		return item, errors.New("需要有限的尺寸和平移变换")
	}
	if err := child.SizingError(); err != nil {
		return item, err
	}
	switch child.LayoutAlign {
	case "", "AUTO", "INHERIT", "STRETCH":
	default:
		return item, fmt.Errorf("网格子项的扩张对齐 %s 未支持", child.LayoutAlign)
	}
	if child.LayoutGrow != 0 && child.LayoutGrow != 1 {
		return item, errors.New("网格子项的扩张比例未支持")
	}
	if item.fill[0] || item.fill[1] {
		if child.EnforcedAspectRatio() != 0 || child.SizeLimits != (SizeLimits{}) ||
			child.Kind == "TEXT" || child.Kind == "TEXT_PATH" ||
			child.Kind == "LINE" && (item.fill[0] && child.Width == 0 || item.fill[1] && child.Height == 0) {
			return item, errors.New("该图层的网格填充尺寸未支持")
		}
	}
	aligns, err := d.readGridItemFields(ctx, &item, indices)
	if err != nil {
		return item, err
	}
	for axis, align := range aligns {
		if child.LayoutGrow == 1 && item.fill[axis] {
			// 显式起点对齐且非实例的子层可以使用自动放置的单元格。
			if item.start[axis] < 0 && (align != "MIN" || child.Kind == "INSTANCE") {
				return item, errors.New("网格填充缺少显式轨道锚点")
			}
			if align != "" && align != "AUTO" && align != "MIN" {
				return item, fmt.Errorf("网格填充与对齐 %s 的组合未支持", align)
			}
		}
		switch align {
		case "", "AUTO":
			// Material 的已锚定源子项在未声明对齐时靠起点；自动放置默认居中。
			if item.start[axis] < 0 {
				item.align[axis] = 0.5
			}
		case "MIN":
		case "CENTER":
			item.align[axis] = 0.5
		case "MAX":
			item.align[axis] = 1
		default:
			return item, fmt.Errorf("网格对齐 %s 未支持", align)
		}
	}
	return item, nil
}

func (d *Document) readGridItemFields(ctx context.Context, item *gridItem, indices [2]map[ID]int) ([2]string, error) {
	var aligns [2]string
	err := d.VisitFields(ctx, item.node.ID, func(field *kiwi.Field, raw []byte) error {
		switch field.Name {
		case "gridColumnAnchor", "gridRowAnchor":
			axis := 0
			if field.Name == "gridRowAnchor" {
				axis = 1
			}
			id, err := readID(ctx, field, raw)
			if err != nil {
				return err
			}
			i, found := indices[axis][id]
			if !found {
				return fmt.Errorf("找不到锚定轨道 %s", id)
			}
			item.start[axis] = i
		case "gridColumnSpan", "gridRowSpan":
			axis := 0
			if field.Name == "gridRowSpan" {
				axis = 1
			}
			span, err := readScalar[uint32](ctx, field, raw)
			if err != nil {
				return err
			}
			if span > uint32(len(indices[axis])) {
				return errors.New("网格跨度超出轨道范围")
			}
			item.span[axis] = int(max(1, span))
		case "gridChildHorizontalAlign", "gridChildVerticalAlign":
			axis := 0
			if field.Name == "gridChildVerticalAlign" {
				axis = 1
			}
			align, err := readEnum(ctx, field, raw)
			if err != nil {
				return err
			}
			if align == "" {
				return errors.New("未知的网格对齐")
			}
			aligns[axis] = align
		}
		return nil
	})
	return aligns, err
}

type gridTrackBounds struct {
	start, end float64
}

func (axis gridAxis) measure(size, leading, trailing float32) []gridTrackBounds {
	remainder := float64(size) - float64(leading) - float64(trailing) - float64(axis.gap)*float64(len(axis.tracks)-1)
	var fractions float64
	for _, track := range axis.tracks {
		remainder -= track.fixed
		fractions += track.fraction
	}
	unit := axis.fractionUnit(remainder, fractions)
	bounds := make([]gridTrackBounds, len(axis.tracks))
	start := float64(leading)
	for i, track := range axis.tracks {
		end := start + track.fixed + max(track.minimum, track.fraction*unit)
		bounds[i] = gridTrackBounds{start: start, end: end}
		start = end + float64(axis.gap)
	}
	return bounds
}

func gridCell(bounds []gridTrackBounds, start, span int) (float64, float64) {
	begin := bounds[start].start
	return begin, bounds[start+span-1].end - begin
}
