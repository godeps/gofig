package preview

import (
	"context"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
)

// OccurrencePaths 将实际放置 ID 映射到要绘制的完整实例后代路径。
type OccurrencePaths map[figcodec.ID][]string

func (b *frameBuilder) visitScopedInstance(ctx context.Context, node figcodec.Node, viewport, parent [6]float32, paths []string) error {
	placed, err := b.layout.measure(ctx, node)
	if err != nil {
		return err
	}
	placed.Transform, _ = placed.SceneAffineTransform()
	b.selectionViewport = viewport
	if !b.isolateOccurrence {
		parent = multiply(viewport, parent)
	}
	var masks paintMasks
	if err := b.visitInstancePaths(ctx, placed, parent, &masks, b.selectionPaths(paths)); err != nil {
		return err
	}
	masks.finish(b)
	return nil
}

// 布尔值为 true 的路径绘制整棵子树，false 的路径只提供祖先上下文。
func (b *frameBuilder) selectionPaths(paths []string) map[string]bool {
	selected := make(map[string]bool, len(paths))
	for _, path := range paths {
		selected[path] = true
		for prefix, part, ok := strings.CutLast(path, "/"); ok; prefix, part, ok = strings.CutLast(prefix, "/") {
			if _, seen := selected[prefix]; !seen {
				selected[prefix] = false
			}
			// 路径只记录嵌套实例，普通容器沿同一前缀下的源图层树查找。
			id, err := figcodec.ParseID(part)
			if err != nil {
				break
			}
			for node, found := b.doc.Node(id); found && node.HasParent; {
				parent, found := b.doc.Node(node.Parent)
				if !found || parent.Kind == "SYMBOL" || parent.Kind == "CANVAS" || parent.Kind == "DOCUMENT" {
					break
				}
				parentPath := prefix + "/" + parent.ID.String()
				if _, seen := selected[parentPath]; seen {
					break
				}
				selected[parentPath] = false
				node = parent
			}
		}
	}
	return selected
}
