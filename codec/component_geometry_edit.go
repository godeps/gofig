package codec

import (
	"context"
	"fmt"
	"strings"

	"github.com/godeps/gofig/codec/kiwi"
)

// SetInstanceChildGeometry 保存一个放置中自由定位子层的局部几何。
// path 使用 WalkInstance 返回的完整路径。坐标已处于显示空间。
func (d *Document) SetInstanceChildGeometry(ctx context.Context, path string, change GeometryChange) (Node, error) {
	owner, relative, child := strings.Cut(path, "/")
	id, err := ParseID(owner)
	if err != nil || !child || len(relative) == 0 || len(path) > 8192 {
		return Node{}, fmt.Errorf("实例子层路径无效: %q", path)
	}
	geometry := GeometryChange{X: change.X, Y: change.Y, Width: change.Width, Height: change.Height}
	if change != geometry || change == (GeometryChange{}) {
		return Node{}, fmt.Errorf("实例子层几何编辑需要坐标或尺寸")
	}
	target, err := d.instanceGeometryTarget(ctx, id, path)
	if err != nil {
		return Node{}, err
	}
	node := target.Layer
	patch := make(map[string]any, 2)
	if change.X != nil {
		node.Transform[2] = *change.X
	}
	if change.Y != nil {
		node.Transform[5] = *change.Y
	}
	if !finite(node.Transform[2]) || !finite(node.Transform[5]) {
		return Node{}, fmt.Errorf("实例子层 %s 的坐标无效", path)
	}
	if node.Transform != target.Layer.Transform {
		patch["transform"] = encodeMatrix(node.Transform)
	}
	if change.Width != nil {
		node.Width = *change.Width
	}
	if change.Height != nil {
		node.Height = *change.Height
	}
	if node.Width != target.Layer.Width || node.Height != target.Layer.Height {
		if !node.HasSize || !finite(node.Width) || !finite(node.Height) || node.Width < 0 || node.Height < 0 {
			return Node{}, fmt.Errorf("实例子层 %s 的尺寸无效", path)
		}
		// 只有解析形状可直接使用新边界。位图、矢量轮廓、文字与子树需要额外重排。
		if len(node.Children) != 0 || target.Definition != (ID{}) ||
			!node.SupportsRectCorners() && node.Kind != "ELLIPSE" ||
			target.FillOutline.Paths != nil || target.StrokeOutline.Paths != nil {
			return Node{}, fmt.Errorf("调整实例子层 %s 的尺寸需要重建轮廓或子树", path)
		}
		patch["size"] = map[string]any{"x": node.Width, "y": node.Height}
	}
	if len(patch) == 0 {
		return target.Layer, nil
	}
	if d.IsBooleanOperand(node.ID) {
		return Node{}, fmt.Errorf("实例操作数 %s 的几何更改需要重算放置的布尔轮廓", path)
	}
	rawPath, err := d.instanceGeometryWritePath(ctx, id, relative)
	if err != nil {
		return Node{}, err
	}
	index := d.nodeRef(id).recordIndex
	original := d.records[index]
	patched, err := d.encodeDerivedInstanceGeometry(ctx, original, rawPath, patch)
	if err != nil {
		return Node{}, err
	}
	d.records[index] = patched
	reopened, err := d.instanceGeometryTarget(ctx, id, path)
	if err == nil && (reopened.Layer.Transform != node.Transform || reopened.Layer.Width != node.Width || reopened.Layer.Height != node.Height) {
		err = fmt.Errorf("实例子层 %s 的派生编辑未生效", path)
	}
	if err != nil {
		d.records[index] = original
		return Node{}, err
	}
	d.edited = true
	return node, nil
}

func (d *Document) instanceGeometryTarget(ctx context.Context, id ID, path string) (InstanceOccurrence, error) {
	var target InstanceOccurrence
	var parent Node
	var locked bool
	err := d.WalkInstance(ctx, id, func(current InstanceOccurrence, children func() error) error {
		if current.Path == path {
			if current.Layer.Internal || current.Layer.Locked || locked ||
				parent.autoLayout() && !current.Layer.LayoutAbsolute {
				return fmt.Errorf("实例子层 %s 被锁定或需要重排自动布局", path)
			}
			target = current
		}
		prior, priorLocked := parent, locked
		parent, locked = current.Layer, locked || current.Layer.Locked
		defer func() { parent, locked = prior, priorLocked }()
		return children()
	})
	if err != nil {
		return InstanceOccurrence{}, err
	}
	if target.Path == "" {
		return InstanceOccurrence{}, fmt.Errorf("实例子层 %s 未找到", path)
	}
	return target, nil
}

func (d *Document) instanceGeometryWritePath(ctx context.Context, id ID, relative string) ([]ID, error) {
	geometry, err := d.InstanceGeometry(ctx, id)
	if err != nil {
		return nil, err
	}
	resolved, err := d.ResolveInstanceEdits(ctx, geometry)
	if err != nil {
		return nil, err
	}
	return d.resolvedGeometryWritePath(resolved, relative)
}

func (d *Document) resolvedGeometryWritePath(resolved InstanceGeometry, relative string) ([]ID, error) {
	if edit, exists := resolved.Derived[relative]; exists {
		// 匹配已有行所使用的原稿覆盖键，避免同一目标出现两种路径表示。
		return edit.Path, nil
	}
	if edit, exists := resolved.Overrides[relative]; exists {
		return edit.Path, nil
	}
	var result []ID
	for segment := range strings.SplitSeq(relative, "/") {
		id, err := ParseID(segment)
		if err != nil {
			return nil, err
		}
		if node := d.nodeRef(id); node != nil && node.OverrideKey != nil {
			id = *node.OverrideKey
		}
		result = append(result, id)
	}
	return result, nil
}

type instanceGeometryPatch struct {
	path   []ID
	fields map[string]any
}

func (d *Document) encodeDerivedInstanceGeometry(ctx context.Context, original []byte, path []ID, patch map[string]any) ([]byte, error) {
	return d.encodeDerivedInstanceGeometries(ctx, original, []instanceGeometryPatch{{path: path, fields: patch}})
}

func (d *Document) encodeDerivedInstanceGeometries(ctx context.Context, original []byte, patches []instanceGeometryPatch) ([]byte, error) {
	field := d.node.Field("derivedSymbolData")
	if field == nil || field.RecordArrayElement() == nil {
		return nil, fmt.Errorf("文件 schema 缺少实例派生几何")
	}
	raw, err := lookupField(ctx, d.node, original, field.Name)
	if err != nil {
		return nil, err
	}
	var records [][]byte
	last := make(map[string]int)
	def := field.RecordArrayElement()
	if raw != nil {
		err := field.VisitRecords(ctx, raw, func(def *kiwi.Definition, record []byte) error {
			guid := def.Field("guidPath")
			encoded, err := lookupField(ctx, def, record, "guidPath")
			if err != nil {
				return err
			}
			rowPath, err := readInstancePath(ctx, guid, encoded)
			if err != nil {
				return err
			}
			last[InstancePathKey(rowPath)] = len(records)
			records = append(records, record)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	for _, patch := range patches {
		key := InstancePathKey(patch.path)
		index, exists := last[key]
		var row []byte
		if exists {
			row = records[index]
		}
		row, err = instancePaletteRow(ctx, def, patch.path, row, nil)
		if err != nil {
			return nil, err
		}
		encoded := make(map[string][]byte, len(patch.fields))
		for name, value := range patch.fields {
			encoded[name], err = encodeOccurrenceField(ctx, def, name, value)
			if err != nil {
				return nil, err
			}
		}
		row, err = def.Rewrite(ctx, row, encoded)
		if err != nil {
			return nil, err
		}
		if exists {
			records[index] = row
		} else {
			last[key] = len(records)
			records = append(records, row)
		}
	}
	next, err := field.EncodeRecords(records)
	if err != nil {
		return nil, err
	}
	return d.node.Rewrite(ctx, original, map[string][]byte{field.Name: next})
}
