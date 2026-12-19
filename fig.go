// Package fig 提供可嵌入 Go 应用的 Figma 本地文档操作。
package fig

import (
	"context"
	"fmt"
	"io"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/preview"
	"github.com/godeps/gofig/render"
)

// ID 标识文件内的图层。
type ID = figcodec.ID

// Layer 描述一个文件中的图层。
type Layer = figcodec.Node

// InstanceSource 描述从原始放置记录读取的实例证据。
type InstanceSource = figcodec.InstanceSource

// MissingComponentError 表示实例引用的主组件在当前 FIG 中缺失。
type MissingComponentError = figcodec.MissingComponentError

// LayerSpec 描述待添加的可编辑图层。
type LayerSpec = figcodec.LayerSpec

// Bounds 描述父图层坐标内的矩形。
type Bounds = figcodec.Bounds

// Color 是各通道范围为 0 到 1 的 RGBA 色。
type Color = figcodec.Color

// Viewport 指定预览在页面坐标系中的范围和输出像素尺寸。
type Viewport = preview.Viewport

// ParseID 读取从 Figma 复制的 sessionID:localID 图层标识。
func ParseID(id string) (ID, error) {
	return figcodec.ParseID(id)
}

// Document 是独立的本地设计文档。同一文档的操作应串行调用。
type Document struct {
	model *figcodec.Document
}

// Open 读取文档。source 在整个编辑与保存期间需保持可读且内容不变。
// Large sources use compact summaries. Both representations preserve all
// editable records. Use OpenExpanded for workloads that touch most layers.
func Open(ctx context.Context, source io.ReaderAt, size int64) (*Document, error) {
	return openWith(ctx, source, size, figcodec.OpenAdaptiveDocument)
}

// OpenExpanded selects full node storage even for large documents.
func OpenExpanded(ctx context.Context, source io.ReaderAt, size int64) (*Document, error) {
	return openWith(ctx, source, size, figcodec.OpenDocument)
}

// OpenCompact forces compact source summaries with a sparse edit overlay
// even for small documents. All records are decoded and validated.
func OpenCompact(ctx context.Context, source io.ReaderAt, size int64) (*Document, error) {
	return openWith(ctx, source, size, figcodec.OpenCompactDocument)
}

func openWith(ctx context.Context, source io.ReaderAt, size int64, open func(context.Context, *figcodec.Archive) (*figcodec.Document, error)) (*Document, error) {
	archive, err := figcodec.OpenArchive(source, size)
	if err != nil {
		return nil, err
	}
	doc, err := open(ctx, archive)
	if err != nil {
		return nil, err
	}
	return &Document{model: doc}, nil
}

// CompactStats reports how many nodes are materialized in the edit overlay.
func (d *Document) CompactStats() figcodec.CompactStats { return d.model.CompactStats() }

// Recompact releases compact edit overlays at a host-selected idle boundary.
func (d *Document) Recompact(ctx context.Context) (bool, error) { return d.model.Recompact(ctx) }

// RecompactIfNeeded applies the host's compact overlay-entry budget.
func (d *Document) RecompactIfNeeded(ctx context.Context, maxOverlayEntries int) (bool, error) {
	return d.model.RecompactIfNeeded(ctx, maxOverlayEntries)
}

// LookupLayer reads a selected FIG layer using the read-only structural scan.
// The returned count is the number of live nodes. Unlike Open, it does not
// perform full semantic decoding of unrelated nodes.
func LookupLayer(ctx context.Context, source io.ReaderAt, size int64, id ID) (Layer, int, bool, error) {
	archive, e := figcodec.OpenArchive(source, size)
	if e != nil {
		return Layer{}, 0, false, e
	}
	return figcodec.LookupLayer(ctx, archive, id)
}

// New 创建带有首个空白页面的文档。
func New(ctx context.Context, pageName string) (*Document, error) {
	doc, err := figcodec.NewDocument(ctx, pageName)
	if err != nil {
		return nil, err
	}
	return &Document{model: doc}, nil
}

// Pages 返回文件保存顺序中的页面 ID。
func (d *Document) Pages() []ID { return d.model.Pages() }

// Layer 返回图层概要副本及图层存在状态。
func (d *Document) Layer(id ID) (Layer, bool) { return d.model.Node(id) }

// InstanceSource 读取原始放置及覆盖证据。主组件缺失时也可读取。
func (d *Document) InstanceSource(ctx context.Context, id ID) (InstanceSource, error) {
	return d.model.InstanceSource(ctx, id)
}

// AddLayer 在指定页面或容器中创建独立图层。
func (d *Document) AddLayer(ctx context.Context, spec LayerSpec) (ID, error) {
	return d.model.AddLayer(ctx, spec)
}

// Rename 修改单个图层的名称。
func (d *Document) Rename(ctx context.Context, id ID, name string) error {
	return d.model.Rename(ctx, id, name)
}

// SetText 修改文字层内容并保留其文字属性。
func (d *Document) SetText(ctx context.Context, id ID, text string) error {
	return d.model.SetText(ctx, id, text)
}

// Resize 修改图层尺寸并按 FIG 自由布局约束重新放置子图层。
func (d *Document) Resize(ctx context.Context, id ID, width, height float32) error {
	return d.model.Resize(ctx, id, figcodec.GeometryChange{Width: &width, Height: &height}, false, nil)
}

// ResizeAxis 输入一个尺寸轴，有有效宽高比时由它计算另一轴。
func (d *Document) ResizeAxis(ctx context.Context, id ID, axis string, value float32) error {
	switch axis {
	case "width":
		return d.model.Resize(ctx, id, figcodec.GeometryChange{Width: &value}, true, nil)
	case "height":
		return d.model.Resize(ctx, id, figcodec.GeometryChange{Height: &value}, true, nil)
	default:
		return fmt.Errorf("未知的 FIG 尺寸轴 %q", axis)
	}
}

// Preview 将指定图层转为可交给原生渲染器的绘制帧。
func (d *Document) Preview(ctx context.Context, id ID, viewport Viewport) (render.Frame, error) {
	return preview.Frame(ctx, d.model, id, viewport)
}

// PreviewWithRenderer 使用提供的字体测量变量文字，再生成预览绘制帧。
func (d *Document) PreviewWithRenderer(ctx context.Context, id ID, viewport Viewport, renderer *render.Renderer) (render.Frame, error) {
	return preview.NewLayoutView(d.model, renderer).SelectionFrame(ctx, []ID{id}, viewport)
}

// Write 将文档保存到新输出流。应在成功后发布输出。
func (d *Document) Write(ctx context.Context, output io.Writer) error {
	return d.model.Write(ctx, output)
}

// NewLayoutSession creates an opt-in dependency-aware layout view for
// repeated previews. Unsupported documents automatically use fresh views.
func (d *Document) NewLayoutSession(renderer *render.Renderer) *preview.LayoutSession {
	return preview.NewLayoutSession(d.model, renderer)
}

// RepackSource moves edited records into independent pages at an idle point.
// It temporarily requires space for a second copy of the live wire bytes.
func (d *Document) RepackSource(ctx context.Context) (bool, error) { return d.model.RepackSource(ctx) }
