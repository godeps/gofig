package codec

import (
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/godeps/gofig/codec/kiwi"
	figrender "github.com/godeps/gofig/render"
)

var identityPathMatrix = [6]float32{1, 0, 0, 0, 1, 0}

func booleanPathOp(operation string) figrender.PathOperation {
	switch operation {
	case "UNION":
		return figrender.PathUnion
	case "SUBTRACT":
		return figrender.PathSubtract
	case "INTERSECT":
		return figrender.PathIntersect
	case "XOR":
		return figrender.PathXOR
	default:
		return 0
	}
}

// SetBooleanOperation 修改组合运算，并使该结果及引用它的外层布尔轮廓失效。
func (d *Document) SetBooleanOperation(ctx context.Context, id ID, operation string) error {
	node := d.mutableNode(id)
	if node == nil || node.Kind != "BOOLEAN_OPERATION" || booleanPathOp(operation) == 0 {
		return fmt.Errorf("无效的 FIG 布尔图层或运算 %q", operation)
	}
	if node.BooleanOperation == operation {
		return nil
	}
	if err := d.checkPlacedBooleanEdits(ctx, node); err != nil {
		return err
	}
	if err := d.patchFields(ctx, node, map[string]any{"booleanOperation": operation}); err != nil {
		return err
	}
	node.BooleanOperation = operation
	d.invalidateBooleansFrom(node)
	return nil
}

func (d *Document) invalidateBoolean(id ID) {
	if d.dirtyBooleans == nil {
		d.dirtyBooleans = make(map[ID]bool)
	}
	d.dirtyBooleans[id] = true
}

func (d *Document) invalidateBooleansAbove(node *Node) {
	if node.HasParent {
		d.invalidateBooleansFrom(d.nodeRef(node.Parent))
	}
}

// IsBooleanOperand 报告图层是否位于布尔运算的操作数子树中。
func (d *Document) IsBooleanOperand(id ID) bool {
	for node := d.nodeRef(id); node != nil && node.HasParent; {
		node = d.nodeRef(node.Parent)
		if node != nil && node.Kind == "BOOLEAN_OPERATION" {
			return true
		}
	}
	return false
}

func (d *Document) invalidateBooleansFrom(node *Node) {
	for ; node != nil; node = d.nodeRef(node.Parent) {
		if node.Kind == "BOOLEAN_OPERATION" {
			d.invalidateBoolean(node.ID)
		}
		if !node.HasParent {
			break
		}
	}
}

// booleanPaintRoots 给出填充或描边几何改变时须检查的布尔祖先链起点。
func (d *Document) booleanPaintRoots(ctx context.Context, node *Node, stroke bool) []*Node {
	first := d.nodeRef(node.Parent)
	if stroke && node.Kind == "BOOLEAN_OPERATION" {
		first = node
	}
	if !node.Internal {
		return []*Node{first}
	}
	roots := []*Node{first}
	resolver := NewStyleResolver(d)
	for _, id := range d.order {
		owner := d.nodeRef(id)
		if owner.Internal {
			continue
		}
		for _, fields := range [...]paintFields{fillFields, strokeFields} {
			source, _, err := resolver.paintSource(ctx, id, fields)
			if err != nil || source == node.ID {
				parent := d.nodeRef(owner.Parent)
				if fields == strokeFields && owner.Kind == "BOOLEAN_OPERATION" {
					parent = owner
				}
				roots = append(roots, parent)
			}
		}
	}
	return roots
}

func (d *Document) changesBooleanFill(ctx context.Context, node *Node) bool {
	if node.Internal {
		return true
	}
	if !d.IsBooleanOperand(node.ID) || node.Kind == "BOOLEAN_OPERATION" {
		return false
	}
	resolver := NewStyleResolver(d)
	fills, err := resolver.Paints(ctx, node.ID, false)
	if err != nil || slices.ContainsFunc(fills, func(fill Paint) bool { return fill.Visible && fill.Kind == "IMAGE" }) {
		return true
	}
	// 新填充可见且不透明。原填充已贡献区域时，换色和换渐变均可保留原轮廓。
	if node.StrokeWeight <= 0 || slices.ContainsFunc(fills, drawsPathPaint) {
		return false
	}
	strokes, err := resolver.Paints(ctx, node.ID, true)
	return err != nil || slices.ContainsFunc(strokes, drawsPathPaint)
}

// BooleanGeometry 读取结果轮廓，或用当前操作数求值。空结果的轮廓数组为空。
func (d *Document) BooleanGeometry(ctx context.Context, id ID) (fills, strokes []GeometryPath, err error) {
	node := d.nodeRef(id)
	if node == nil || node.Kind != "BOOLEAN_OPERATION" {
		return nil, nil, fmt.Errorf("FIG 布尔图层不存在: %s", id)
	}
	return d.newBooleanResolver().geometry(ctx, node)
}

// BooleanPaintGeometry evaluates current operands, as the canvas does even when an
// imported file also carries an older fillGeometry cache. The saved outline remains
// available for shapes the archive cannot reconstruct and for flattened operations.
func (d *Document) BooleanPaintGeometry(ctx context.Context, id ID) ([]GeometryPath, error) {
	node := d.nodeRef(id)
	if node == nil || node.Kind != "BOOLEAN_OPERATION" {
		return nil, fmt.Errorf("没有布尔图层 %s", id)
	}
	r := d.newBooleanResolver()
	r.live = true
	paths, _, err := r.fillGeometry(ctx, node)
	return paths, err
}

type booleanResolver struct {
	live   bool
	doc    *Document
	styles *StyleResolver
	fills  map[ID][]GeometryPath
	bounds map[ID][4]float32
}

func (d *Document) newBooleanResolver() *booleanResolver {
	return &booleanResolver{
		doc: d, styles: NewStyleResolver(d),
		fills: make(map[ID][]GeometryPath), bounds: make(map[ID][4]float32),
	}
}

func (r *booleanResolver) geometry(ctx context.Context, node *Node) (fills, strokes []GeometryPath, err error) {
	fills, recalculate, err := r.fillGeometry(ctx, node)
	if err != nil {
		return nil, nil, err
	}
	if recalculate {
		// 布尔层的描边沿当前结果路径实时绘制，不依赖随填充轮廓一起失效的
		// strokeGeometry。写回时只需保存新的结果填充路径。
		return fills, nil, nil
	}
	strokes, _, err = r.doc.savedGeometry(ctx, node.ID, true, true)
	return fills, strokes, err
}

func (r *booleanResolver) fillGeometry(ctx context.Context, node *Node) ([]GeometryPath, bool, error) {
	operation := booleanPathOp(node.BooleanOperation)
	if operation == 0 {
		return nil, false, fmt.Errorf("FIG 布尔图层 %s 使用未知运算 %q", node.ID, node.BooleanOperation)
	}
	if r.live && node.Radius == 0 && slices.ContainsFunc(node.Children, func(id ID) bool {
		child := r.doc.nodeRef(id)
		return child != nil && child.Visible && !child.Internal
	}) {
		if paths, ok := r.fills[node.ID]; ok {
			return paths, true, nil
		}
		path, err := r.combineChildren(ctx, node, operation)
		if err == nil {
			return r.resultGeometry(ctx, node, path)
		}
		if ctx.Err() != nil || r.doc.dirtyBooleans[node.ID] {
			return nil, true, err
		}
	}
	if !r.doc.dirtyBooleans[node.ID] {
		fills, present, err := r.doc.savedGeometry(ctx, node.ID, false, true)
		if present || err != nil {
			return fills, false, err
		}
	}
	if fills, ok := r.fills[node.ID]; ok {
		return fills, true, nil
	}
	if node.Radius != 0 {
		return nil, true, fmt.Errorf("FIG 布尔图层 %s 需要重新计算结果圆角", node.ID)
	}
	path, err := r.combineChildren(ctx, node, operation)
	if err != nil {
		return nil, true, fmt.Errorf("计算 FIG 布尔图层 %s: %w", node.ID, err)
	}
	return r.resultGeometry(ctx, node, path)
}

func (r *booleanResolver) resultGeometry(ctx context.Context, node *Node, path figrender.PathResult) ([]GeometryPath, bool, error) {
	var fills []GeometryPath
	if len(path.Data) != 0 && path.Bounds[2] > path.Bounds[0] && path.Bounds[3] > path.Bounds[1] {
		winding := "NONZERO"
		if path.EvenOdd {
			winding = "EVENODD"
		}
		if err := validatePath(ctx, path.Data); err != nil {
			return nil, true, err
		}
		fills = []GeometryPath{{Commands: path.Data, WindingRule: winding}}
		r.bounds[node.ID] = path.Bounds
	}
	r.fills[node.ID] = fills
	return fills, true, nil
}

func (r *booleanResolver) combineChildren(ctx context.Context, node *Node, operation figrender.PathOperation) (figrender.PathResult, error) {
	var paths []figrender.PathOperand
	for _, id := range node.Children {
		if err := ctx.Err(); err != nil {
			return figrender.PathResult{}, err
		}
		child := r.doc.nodeRef(id)
		if child == nil {
			return figrender.PathResult{}, fmt.Errorf("缺少操作数 %s", id)
		}
		if !child.Visible || child.Internal {
			continue
		}
		if len(paths) == 4096 {
			return figrender.PathResult{}, kiwi.ErrLimit
		}
		path, err := r.operand(ctx, child)
		if err != nil {
			return figrender.PathResult{}, fmt.Errorf("操作数 %s: %w", id, err)
		}
		path.Matrix = child.Transform
		paths = append(paths, path)
	}
	return figrender.CombinePaths(ctx, operation, paths)
}

func (r *booleanResolver) operand(ctx context.Context, node *Node) (figrender.PathOperand, error) {
	if node.Kind == "BOOLEAN_OPERATION" {
		// 嵌套运算提供自身的填充区域，外层组合按其局部矩阵放置。
		paths, _, err := r.fillGeometry(ctx, node)
		if err != nil {
			return figrender.PathOperand{}, err
		}
		return unionGeometry(ctx, paths)
	}
	fills, err := r.styles.Paints(ctx, node.ID, false)
	if err != nil {
		return figrender.PathOperand{}, err
	}
	if slices.ContainsFunc(fills, func(fill Paint) bool { return fill.Visible && fill.Kind == "IMAGE" }) {
		return figrender.PathOperand{}, fmt.Errorf("不支持图片填充操作数")
	}
	if node.StrokeWeight <= 0 || node.Kind == "GROUP" || node.Kind == "FRAME" || node.Kind == "SYMBOL" {
		return r.operandShape(ctx, node)
	}
	strokes, err := r.styles.Paints(ctx, node.ID, true)
	if err != nil {
		return figrender.PathOperand{}, err
	}
	if !slices.ContainsFunc(strokes, drawsPathPaint) {
		return r.operandShape(ctx, node)
	}
	filled := slices.ContainsFunc(fills, drawsPathPaint)
	if node.Kind == "VECTOR" {
		return r.strokedVectorOperand(ctx, node, filled)
	}
	path, err := r.operandShape(ctx, node)
	if err != nil {
		return figrender.PathOperand{}, err
	}
	path.StrokeWidth, path.StrokeAlign, path.IncludeFill = node.StrokeWeight, node.StrokeAlign, filled
	return path, nil
}

func (r *booleanResolver) operandShape(ctx context.Context, node *Node) (figrender.PathOperand, error) {
	switch node.Kind {
	case "GROUP", "FRAME", "SYMBOL":
		// 容器参与布尔运算时只贡献它的可见子层。
		if node.Stack.Direction != "" && node.Stack.Direction != "NONE" {
			return figrender.PathOperand{}, fmt.Errorf("容器操作数需要自动布局")
		}
		combined, err := r.combineChildren(ctx, node, figrender.PathUnion)
		return resultOperand(combined), err
	case "VECTOR":
		return r.vectorOperand(ctx, node)
	case "REGULAR_POLYGON", "STAR":
		path, err := node.PolygonOutline()
		return figrender.PathOperand{Shape: figrender.Path, Data: path.Commands}, err
	case "RECTANGLE", "ROUNDED_RECTANGLE":
		if err := r.checkOperandCorners(ctx, node); err != nil {
			return figrender.PathOperand{}, err
		}
		return figrender.PathOperand{Shape: figrender.Rectangle, Width: node.Width, Height: node.Height, Radius: node.Radius}, nil
	case "ELLIPSE":
		if node.Arc != nil && (node.Arc.Inner != 0 || node.Arc.Start != 0 || node.Arc.End != float32(2*math.Pi)) {
			return figrender.PathOperand{}, fmt.Errorf("不支持椭圆弧或环形操作数")
		}
		return figrender.PathOperand{Shape: figrender.Ellipse, Width: node.Width, Height: node.Height}, nil
	default:
		return figrender.PathOperand{}, fmt.Errorf("不支持重新计算 %s 操作数", node.Kind)
	}
}

func drawsPathPaint(p Paint) bool {
	return p.Visible && (p.Opacity > 0 || p.OtherBinding)
}

// CheckBooleanPaint 检查布尔结果路径可使用的真实画笔类型和数据。
// 布尔填充与描边共享同一套路径着色器，但普通图层的描边仍由 CheckStrokePaint 约束。
func CheckBooleanPaint(paint Paint) error {
	if paint.Bound {
		return fmt.Errorf("布尔结果颜料含有未解析的变量绑定")
	}
	if _, ok := figrender.ParseBlendMode(paint.BlendMode); !ok {
		return fmt.Errorf("布尔结果颜料使用未知混合模式 %q", paint.BlendMode)
	}
	switch paint.Kind {
	case "SOLID", "PATTERN", "NOISE", "CUSTOM":
		return nil
	case "GRADIENT_LINEAR", "GRADIENT_RADIAL", "GRADIENT_ANGULAR", "GRADIENT_DIAMOND":
		if paint.Gradient == nil {
			return fmt.Errorf("布尔结果渐变缺少渐变参数")
		}
		return nil
	case "IMAGE":
		return CheckImagePaint(paint)
	default:
		return fmt.Errorf("布尔结果不支持颜料类型 %q", paint.Kind)
	}
}

func (r *booleanResolver) checkOperandCorners(ctx context.Context, node *Node) error {
	return r.doc.VisitFields(ctx, node.ID, func(field *kiwi.Field, raw []byte) error {
		switch field.Name {
		case "rectangleTopLeftCornerRadius", "rectangleTopRightCornerRadius", "rectangleBottomLeftCornerRadius", "rectangleBottomRightCornerRadius", "cornerSmoothing":
			value, err := readScalar[float32](ctx, field, raw)
			if err != nil {
				return err
			}
			if field.Name == "cornerSmoothing" && value != 0 || field.Name != "cornerSmoothing" && value != node.Radius {
				return fmt.Errorf("不支持独立半径或光滑圆角操作数")
			}
		}
		return nil
	})
}

func (r *booleanResolver) vectorOperand(ctx context.Context, node *Node) (figrender.PathOperand, error) {
	paths, _, err := r.doc.savedGeometry(ctx, node.ID, false, true)
	if err != nil {
		return figrender.PathOperand{}, err
	}
	network, err := r.doc.VectorNetwork(ctx, node.ID)
	if err != nil {
		return figrender.PathOperand{}, err
	}
	if network != nil {
		switch {
		case len(paths) == 0:
			if node.Radius != 0 || slices.ContainsFunc(network.Vertices, func(v VectorVertex) bool {
				return v.CornerRadius != nil && *v.CornerRadius != 0
			}) {
				return figrender.PathOperand{}, fmt.Errorf("矢量操作数缺少已保存的圆角轮廓")
			}
			covered := make([]bool, len(network.Segments))
			for _, region := range network.Regions {
				for _, loop := range region.Loops {
					for _, index := range loop {
						covered[index] = true
					}
				}
			}
			if slices.Contains(covered, false) {
				return figrender.PathOperand{}, fmt.Errorf("矢量操作数缺少已保存的开放网络轮廓")
			}
			paths, err = network.RegionPaths(ctx)
			if err != nil {
				return figrender.PathOperand{}, err
			}
		case len(paths) == len(network.Regions):
			for i := range paths {
				paths[i].WindingRule = network.Regions[i].WindingRule
			}
		case len(paths) == 1 && len(network.Regions) > 0:
			rule := network.Regions[0].WindingRule
			if !slices.ContainsFunc(network.Regions, func(region VectorRegion) bool { return region.WindingRule != rule }) {
				paths[0].WindingRule = rule
			}
		}
	}
	if len(paths) == 0 {
		return figrender.PathOperand{}, fmt.Errorf("矢量操作数缺少支持的填充轮廓")
	}
	return unionGeometry(ctx, paths)
}

func unionGeometry(ctx context.Context, geometry []GeometryPath) (figrender.PathOperand, error) {
	paths := make([]figrender.PathOperand, len(geometry))
	for i, path := range geometry {
		if path.Style != 0 {
			return figrender.PathOperand{}, fmt.Errorf("不支持带独立区域样式的布尔轮廓")
		}
		paths[i] = figrender.PathOperand{Shape: figrender.Path, Matrix: identityPathMatrix, Data: path.Commands, EvenOdd: path.WindingRule == "EVENODD"}
	}
	if len(paths) == 1 {
		return paths[0], nil
	}
	combined, err := figrender.CombinePaths(ctx, figrender.PathUnion, paths)
	return resultOperand(combined), err
}

func resultOperand(path figrender.PathResult) figrender.PathOperand {
	return figrender.PathOperand{Shape: figrender.Path, Matrix: identityPathMatrix, Data: path.Data, EvenOdd: path.EvenOdd}
}

// ResolvedBooleanEdits 返回已计算结果轮廓及紧边界的快照。源图层和归档保持只读。
func (d *Document) ResolvedBooleanEdits(ctx context.Context) (*Document, error) {
	if len(d.dirtyBooleans) == 0 {
		return d, nil
	}
	roots := make([]*Node, 0, len(d.dirtyBooleans))
	for id := range d.dirtyBooleans {
		roots = append(roots, d.nodeRef(id))
	}
	if err := d.checkPlacedBooleanEdits(ctx, roots...); err != nil {
		return nil, err
	}
	snapshot := *d
	if err := snapshot.edit(func(draft *Document) error {
		return d.resolveBooleanEdits(ctx, draft)
	}, true); err != nil {
		return nil, err
	}
	return &snapshot, nil
}

func (d *Document) resolveBooleanEdits(ctx context.Context, draft *Document) error {
	draft.blobs = slices.Clone(d.blobs)
	draft.dirtyBooleans = nil
	resolver := d.newBooleanResolver()
	for _, id := range d.order {
		if !d.dirtyBooleans[id] {
			continue
		}
		fills, _, err := resolver.geometry(ctx, d.nodeRef(id))
		if err != nil {
			return err
		}
		node := draft.mutableNode(id)
		bounds := resolver.bounds[id]
		fields := make(map[string]any, 4)
		if len(fills) != 0 {
			if err := draft.refitBoolean(ctx, node, bounds, fields); err != nil {
				return err
			}
		}
		encoded := make([]any, 0, len(fills))
		for _, path := range fills {
			if len(draft.blobs) >= 1_000_000 {
				return kiwi.ErrLimit
			}
			rule := path.WindingRule
			if rule == "EVENODD" {
				rule = "ODD"
			}
			if bounds[0] != 0 || bounds[1] != 0 {
				path.Commands, err = TranslatePath(ctx, path.Commands, -float64(bounds[0]), -float64(bounds[1]))
				if err != nil {
					return err
				}
			}
			encoded = append(encoded, map[string]any{"commandsBlob": uint32(len(draft.blobs)), "windingRule": rule})
			draft.blobs = append(draft.blobs, path.Commands)
		}
		fields["fillGeometry"] = encoded
		if d.node.Field("strokeGeometry") != nil {
			fields["strokeGeometry"] = nil
		}
		if err := draft.patchFields(ctx, node, fields); err != nil {
			return err
		}
	}
	return nil
}

func (d *Document) refitBoolean(ctx context.Context, node *Node, bounds [4]float32, fields map[string]any) error {
	width, height := bounds[2]-bounds[0], bounds[3]-bounds[1]
	if width != node.Width || height != node.Height || !node.HasSize {
		fields["size"] = map[string]any{"x": width, "y": height}
		node.Width, node.Height, node.HasSize = width, height, true
	}
	x, y := bounds[0], bounds[1]
	if x == 0 && y == 0 {
		return nil
	}
	// 移动结果局部原点，同时抵消各操作数的位移，保持操作数的页面坐标。
	node.Transform = multiplyTransform(node.Transform, [6]float32{1, 0, x, 0, 1, y})
	fields["transform"] = encodeMatrix(node.Transform)
	for _, id := range node.Children {
		child := d.mutableNode(id)
		child.Transform[2] -= x
		child.Transform[5] -= y
		if err := d.patchFields(ctx, child, map[string]any{"transform": encodeMatrix(child.Transform)}); err != nil {
			return err
		}
	}
	return nil
}
