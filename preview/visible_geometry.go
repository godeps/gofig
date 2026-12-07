package preview

import (
	"context"

	figcodec "github.com/godeps/gofig/codec"
)

// VisibleGeometry 是完成排版、变量和实例覆盖解析的可见图层。
type VisibleGeometry struct {
	Node figcodec.Node
	// Transform 使用选区坐标系，PageTransform 始终使用页面坐标系。
	Transform     [6]float32
	PageTransform [6]float32
	Occurrence    *figcodec.InstanceOccurrence
	Effects       []figcodec.Effect
	scope         *figcodec.VariableScope
}

// GeometryVisitor 可在当前裁切范围内访问子树，或在子树不再影响范围时跳过。
type GeometryVisitor func(VisibleGeometry, func() error) error

// WalkVisibleGeometry 按照绘制顺序遍历真实图层及实例中的放置，不生成像素或绘制指令。
func (v *LayoutView) WalkVisibleGeometry(ctx context.Context, ids []figcodec.ID, visit GeometryVisitor) error {
	return v.WalkScopedVisibleGeometry(ctx, ids, nil, false, visit)
}

// WalkScopedVisibleGeometry 使用与 ScopedSelectionFrame 相同的放置路径选区。
func (v *LayoutView) WalkScopedVisibleGeometry(ctx context.Context, ids []figcodec.ID, paths OccurrencePaths, isolated bool, visit GeometryVisitor) error {
	doc, err := v.document.ResolvedBooleanEdits(ctx)
	if err != nil {
		return err
	}
	if doc != v.document {
		v = NewLayoutView(doc, v.renderer)
	}
	builder := frameBuilder{doc: doc, layout: v, styles: v.styles, geometry: visit, occurrencePaths: paths, isolateOccurrence: isolated}
	return builder.walkSelected(ctx, ids, identityTransform)
}
