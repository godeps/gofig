package codec

import (
	"context"
	"errors"
	"fmt"

	"github.com/godeps/gofig/codec/kiwi"
)

// 放置缓存描述归档时的操作数。修改主组件前，确认保存时不会继续使用已过期的实例轮廓。
func (d *Document) checkPlacedBooleanEdits(ctx context.Context, roots ...*Node) error {
	var targets map[ID]bool
	for _, root := range roots {
		var booleans []ID
		for n := root; n != nil; n = d.nodeRef(n.Parent) {
			if n.Kind == "BOOLEAN_OPERATION" {
				booleans = append(booleans, n.ID)
			}
			if n.Kind == "SYMBOL" {
				for _, id := range booleans {
					if targets == nil {
						targets = make(map[ID]bool)
					}
					targets[id] = true
				}
				booleans = booleans[:0]
			}
			if !n.HasParent {
				break
			}
		}
	}
	if len(targets) == 0 {
		return nil
	}
	return d.checkPlacedBooleanTargets(ctx, targets)
}

func (d *Document) checkPlacedBooleanTargets(ctx context.Context, targets map[ID]bool) error {
	// 先匹配末段的源 ID 或覆盖键，再解析候选实例的真实目标，避免无关组件的缺失依赖阻塞局部编辑。
	keys := make(map[ID]bool, len(targets))
	for id := range targets {
		keys[id] = true
		if key := d.nodeRef(id).OverrideKey; key != nil {
			keys[*key] = true
		}
	}
	resolver := instancePathResolver{document: d, definitions: NewComponentDefinitionResolver(d), nested: make(map[[2]ID]instanceRouting), active: make(map[ID]bool)}
	for _, id := range d.order {
		owner := d.nodeRef(id)
		if owner.Kind != "INSTANCE" || !owner.HasSymbol {
			continue
		}
		paths, err := d.placedBooleanOutlinePaths(ctx, owner, keys)
		if err != nil {
			return err
		}
		if len(paths) == 0 {
			continue
		}
		routing, err := resolver.nestedRouting(ctx, owner, ID{})
		if err != nil {
			return fmt.Errorf("无法核验实例 %s 的布尔缓存: %w", id, err)
		}
		for _, path := range paths {
			key, node, _, err := resolver.resolveInstancePath(ctx, routing, path, false, nil)
			if _, missing := errors.AsType[missingInstanceSegment](err); missing {
				// 例如换件遗留的旧行，在生效的主组件中没有目标。
				continue
			}
			if err != nil {
				return fmt.Errorf("无法核验实例 %s 的布尔缓存 %s: %w", id, InstancePathKey(path), err)
			}
			if targets[node.ID] {
				return fmt.Errorf("编辑主组件布尔图层 %s 需要重新计算实例 %s/%s 的放置轮廓", node.ID, id, key)
			}
		}
	}
	return nil
}

func (d *Document) placedBooleanOutlinePaths(ctx context.Context, owner *Node, keys map[ID]bool) ([][]ID, error) {
	var paths [][]ID
	err := d.VisitFields(ctx, owner.ID, func(f *kiwi.Field, raw []byte) error {
		if f.Name != "derivedSymbolData" {
			return nil
		}
		return f.VisitRecords(ctx, raw, func(def *kiwi.Definition, record []byte) error {
			var guid []byte
			var outline bool
			err := def.Visit(ctx, record, func(field *kiwi.Field, data []byte) error {
				switch field.Name {
				case "guidPath":
					guid = data
				case "fillGeometry", "strokeGeometry":
					outline = true
				}
				return nil
			})
			if err != nil || !outline || guid == nil {
				return err
			}
			path, err := readInstancePath(ctx, def.Field("guidPath"), guid)
			if err == nil && len(path) != 0 && keys[path[len(path)-1]] {
				paths = append(paths, path)
			}
			return err
		})
	})
	return paths, err
}
