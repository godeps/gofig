package codec

import (
	"context"
	"slices"
)

type occurrenceFlowMove struct {
	from, to [6]float32
}

// 投影只处理同一放置内、容器尺寸不变的平移。先核对布局输入及归档中
// 新旧两组几何，再让普通遍历把平移传给对应的直接子层。
func (w *occurrenceWalk) projectOccurrenceTextFlow(
	ctx context.Context,
	source Node,
	layer InstanceOccurrence,
	scopes []occurrenceContext,
) map[ID]occurrenceFlowMove {
	parent := layer.Layer
	if w.savedLayout || source.Kind != "FRAME" || len(scopes) != 1 || layer.slotLayout {
		return nil
	}
	if parent.Stack.Direction != "HORIZONTAL" && parent.Stack.Direction != "VERTICAL" {
		return nil
	}
	scope := scopes[0]
	if scope.scope == nil || scope.scale != 1 || scope.outerScale != 1 || scope.slotFlow || scope.resize.before != scope.resize.after {
		return nil
	}
	// 与放置记录的上限一致。每个命中的容器最多计算一次旧布局和一次新布局。
	geometry := scope.scope.geometry
	if len(geometry.Overrides) == 0 || len(parent.Children) < 2 || len(parent.Children) > 20_000 {
		return nil
	}
	if !slices.ContainsFunc(parent.Children, func(id ID) bool {
		key := scope.prefix + id.String()
		edit, saved := geometry.Overrides[key], geometry.Derived[key]
		return edit.Size != nil && saved.Size != nil && LiveList(edit.TextData, saved.TextMetrics)
	}) {
		return nil
	}
	doc := w.document
	if !source.HasSize || parent.Width != source.Width || parent.Height != source.Height ||
		!parent.SizeLimits.Equal(source.SizeLimits) || InstanceLayoutChanged(source.Stack, parent.Stack) ||
		doc.checkOccurrenceFlowInput(ctx, layer) != nil {
		return nil
	}
	parent.Stack.Flow = w.flow
	if parent.Stack.Flow == "" {
		owner := doc.nodeRef(geometry.Owner)
		parent.Stack.Flow = doc.layoutFlow(doc.nodeRef(owner.Parent))
	}
	if parent.Stack.unsupportedReflow == "bordersTakeSpace" {
		parent.Stack.unsupportedReflow = ""
	}
	base := make([]Node, 0, len(parent.Children))
	resized := make([]Node, 0, len(parent.Children))
	archived := make([]Node, 0, len(parent.Children))
	changed := false
	for _, id := range parent.Children {
		if ctx.Err() != nil {
			return nil
		}
		child, found := doc.Node(id)
		if !found || child.Parent != parent.ID {
			return nil
		}
		key := scope.prefix + id.String()
		edit, saved := geometry.Overrides[key], geometry.Derived[key]
		if edit.StackPositioning != "" || edit.Visible != nil && *edit.Visible != child.Visible ||
			geometry.ReplacementAt(key) != (ID{}) {
			return nil
		}
		if len(scope.properties) != 0 {
			props, err := w.layerProperties(ctx, child, scopes)
			if err != nil || props.visible.value.Visible != nil || props.text.value.Text != nil || props.slot != nil {
				return nil
			}
		}
		if doc.checkOccurrenceFlowInput(ctx, InstanceOccurrence{Layer: child, Edits: []InstanceEdit{edit, saved}}) != nil {
			return nil
		}
		if child.LayoutAbsolute || !child.Visible || child.Internal {
			continue
		}
		if !child.HasSize || !isTranslation(child.Transform) || child.Kind == "INSTANCE" || child.IsMask || edit.Transform != nil {
			return nil
		}
		layout := edit.ApplyLayout(child, 1)
		limits, err := edit.ApplySizeLimits(child.SizeLimits, 1)
		if err != nil || !limits.Equal(child.SizeLimits) || layout.LayoutGrow != child.LayoutGrow ||
			layout.LayoutAlign != child.LayoutAlign || InstanceLayoutChanged(child.Stack, layout.Stack) {
			return nil
		}
		current := edit.Place(child, 1)
		if current.Width != child.Width || current.Height != child.Height {
			if !occurrenceFlowTextSize(child, edit, saved) {
				return nil
			}
			changed = true
		}
		cached := saved.Place(current, 1)
		if cached.Width != current.Width || cached.Height != current.Height || !isTranslation(cached.Transform) {
			return nil
		}
		base = append(base, child)
		resized = append(resized, current)
		archived = append(archived, cached)
	}
	if !changed {
		return nil
	}
	return doc.occurrenceFlowMoves(ctx, parent, base, resized, archived, scope)
}

func occurrenceFlowTextSize(child Node, edit, saved InstanceEdit) bool {
	literal, ok := edit.TextData["characters"].(string)
	return child.Kind == "TEXT" && occurrenceTextAutoSize(child) && ok && literal != child.Text &&
		edit.Size != nil && saved.Size != nil && *edit.Size == *saved.Size && slices.Equal(edit.Path, saved.Path) &&
		(child.TextFormat.AutoResize != "HEIGHT" || edit.Size[0] == child.Width) && LiveList(edit.TextData, saved.TextMetrics)
}

func (d *Document) occurrenceFlowMoves(
	ctx context.Context,
	parent Node,
	base, resized, archived []Node,
	scope occurrenceContext,
) map[ID]occurrenceFlowMove {
	beforeSize, before, err := d.MeasureStack(ctx, parent, base, [2]bool{})
	if err != nil || beforeSize.Width != parent.Width || beforeSize.Height != parent.Height {
		return nil
	}
	afterSize, after, err := d.MeasureStack(ctx, parent, resized, [2]bool{})
	if err != nil || afterSize.Width != parent.Width || afterSize.Height != parent.Height {
		return nil
	}
	moves := make(map[ID]occurrenceFlowMove)
	for i, saved := range archived {
		original := base[i]
		old, hasOld := before[saved.ID]
		next, hasNext := after[saved.ID]
		if !hasOld || !hasNext || old.Width != original.Width || old.Height != original.Height ||
			next.Width != saved.Width || next.Height != saved.Height || !atOccurrenceFlowPosition(original, old) {
			return nil
		}
		if atOccurrenceFlowPosition(saved, next) {
			continue
		}
		// 任一子层既不匹配旧布局也不匹配新布局时，原缓存仍有优先权。
		// 只替换这次放置明确保存过且能证明属于旧布局的变换。
		if !atOccurrenceFlowPosition(saved, old) || scope.scope.geometry.Derived[scope.prefix+saved.ID.String()].Transform == nil {
			return nil
		}
		transform := saved.Transform
		transform[2], transform[5] = next.X, next.Y
		moves[saved.ID] = occurrenceFlowMove{from: saved.Transform, to: transform}
	}
	return moves
}

func atOccurrenceFlowPosition(node Node, position StackPlacement) bool {
	return sameCachedDistance(node.Transform[2], position.X) && sameCachedDistance(node.Transform[5], position.Y)
}
