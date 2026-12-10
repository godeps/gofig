package codec

import (
	"context"
	"reflect"
	"slices"

	"github.com/godeps/gofig/codec/kiwi"
)

// 图标放置可能残留另一个源矢量的两条作者记录。活动图标须有自己的同款颜料，
// 并由内层放置和外层快照独立保存同一轮廓。旧宽度和颜料均留在原地址。
func (r *instancePathResolver) historicalIconStroke(ctx context.Context, routing instanceRouting, geometry InstanceGeometry,
	edit InstanceEdit, missing missingInstanceSegment) (ID, ID, bool, error) {
	d := r.document
	if !missing.terminal || missing.index != 1 || len(edit.Path) != 2 || routing.root != routing.original ||
		missing.own.root != missing.scope || len(missing.replaced) != 0 ||
		geometry.Scale != 1 || geometry.LayoutSnapshot.Version != 1 ||
		!historicalStrokeFields(edit) || *edit.StrokeWeight <= 0 || !strokeLength(*edit.StrokeWeight) {
		return ID{}, ID{}, false, nil
	}
	placement, old, active := d.nodeRef(edit.Path[0]), d.nodeRef(missing.id), missing.scope
	if placement == nil || placement.Kind != "INSTANCE" || !placement.HasParent || placement.Parent != routing.root.ID ||
		!placement.HasSize || placement.MainSymbol != active.ID ||
		old == nil || !old.HasParent || !active.HasParent || len(active.Children) != 1 {
		return ID{}, ID{}, false, nil
	}
	previous, leaf := d.nodeRef(old.Parent), d.nodeRef(active.Children[0])
	if previous == nil || previous == active || previous.Kind != "SYMBOL" || !previous.HasParent ||
		previous.Parent != active.Parent || !slices.Equal(previous.Children, []ID{old.ID}) ||
		leaf == nil || !leaf.HasParent || leaf.Parent != active.ID || old.Kind != "VECTOR" || leaf.Kind != "VECTOR" ||
		!old.HasSize || !leaf.HasSize || old.Width != leaf.Width || old.Height != leaf.Height ||
		old.Transform != leaf.Transform || old.StrokeAlign != "CENTER" || leaf.StrokeAlign != "CENTER" {
		return ID{}, ID{}, false, nil
	}
	if library := d.nodeRef(active.Parent); library == nil || library.Kind != "FRAME" {
		return ID{}, ID{}, false, nil
	}
	if _, found, err := r.definitions.archivedSwapReference(ctx, placement, routing.root); err != nil || !found {
		return ID{}, ID{}, false, err
	}

	// 两个源矢量的轮廓不同。活动快照必须指向活动矢量自己的放置轮廓。
	archivedOutline, _, err := d.savedGeometry(ctx, old.ID, true, true)
	if err != nil || !validPlacedVectorStroke(archivedOutline) {
		return ID{}, ID{}, false, err
	}
	currentOutline, _, err := d.savedGeometry(ctx, leaf.ID, true, true)
	if err != nil || !validPlacedVectorStroke(currentOutline) || reflect.DeepEqual(archivedOutline, currentOutline) {
		return ID{}, ID{}, false, err
	}
	activePath := []ID{placement.ID, leaf.ID}
	activeKey := InstancePathKey(activePath)
	bounds, outer := geometry.Derived[placement.ID.String()], geometry.Derived[activeKey]
	if _, authored := geometry.Overrides[activeKey]; authored {
		return ID{}, ID{}, false, nil
	}
	if _, cached := geometry.Derived[InstancePathKey(edit.Path)]; cached ||
		!bounds.IsDerivedRecord() || !slices.Equal(bounds.Path, activePath[:1]) ||
		bounds.Size == nil || *bounds.Size != [2]float32{placement.Width, placement.Height} ||
		bounds.Transform == nil || *bounds.Transform != placement.Transform ||
		!outer.IsDerivedRecord() || !slices.Equal(outer.Path, activePath) || !validPlacedVectorStroke(outer.StrokeGeometry) ||
		reflect.DeepEqual(outer.StrokeGeometry, archivedOutline) {
		return ID{}, ID{}, false, nil
	}
	nested, err := d.InstanceGeometry(ctx, placement.ID)
	if err != nil {
		return ID{}, ID{}, false, err
	}
	paint, inner := nested.Overrides[leaf.ID.String()], nested.Derived[leaf.ID.String()]
	scaled := ScaleInstancePlacement(*leaf, nested.Scale)
	width, hasWidth := inner.CachedPresentation["strokeWeight"].(float32)
	if nested.LayoutSnapshot.Version != 1 || !inner.IsDerivedRecord() ||
		!slices.Equal(inner.Path, activePath[1:]) || !slices.Equal(paint.Path, activePath[1:]) ||
		inner.Size == nil || *inner.Size != [2]float32{scaled.Width, scaled.Height} ||
		inner.Transform == nil || *inner.Transform != scaled.Transform ||
		!hasWidth || !sameCachedDistance(width, scaled.StrokeWeight) ||
		!reflect.DeepEqual(inner.StrokeGeometry, outer.StrokeGeometry) ||
		!reflect.DeepEqual(paint.StrokePaints, edit.StrokePaints) {
		return ID{}, ID{}, false, nil
	}
	paint.Path, paint.StrokePaints = nil, nil
	if !reflect.ValueOf(paint).IsZero() {
		return ID{}, ID{}, false, nil
	}
	ok, err := d.historicalStrokeRows(ctx, geometry.Owner, edit)
	return previous.ID, old.ID, ok, err
}

func historicalStrokeFields(edit InstanceEdit) bool {
	if edit.StrokeWeight == nil || edit.OverrideLevel == nil || *edit.OverrideLevel != 1 || len(edit.StrokePaints) != 1 {
		return false
	}
	paint := edit.StrokePaints[0]
	if paint.Kind != "SOLID" || !paint.Visible || paint.ColorBinding == nil || paint.OtherBinding || paint.imagePayload != "" {
		return false
	}
	edit.Path, edit.StrokeWeight, edit.StrokePaints, edit.OverrideLevel = nil, nil, nil, nil
	return reflect.ValueOf(edit).IsZero()
}

// 解析后同一路径的字段会合并。只认可原稿分别声明的宽度和一级颜料，
// 避免多条同名字段被合并掩盖，或把其他种类的旧声明当作这组记录。
func (d *Document) historicalStrokeRows(ctx context.Context, owner ID, edit InstanceEdit) (bool, error) {
	var matching, widths, paints int
	err := d.VisitFields(ctx, owner, func(field *kiwi.Field, raw []byte) error {
		if field.Name != "symbolData" {
			return nil
		}
		return visitRecord(ctx, field, raw, func(field *kiwi.Field, raw []byte) error {
			if field.Name != "symbolOverrides" {
				return nil
			}
			return field.VisitRecords(ctx, raw, func(def *kiwi.Definition, raw []byte) error {
				pathField := def.Field("guidPath")
				rawPath, err := lookupField(ctx, def, raw, pathField.Name)
				if err != nil || rawPath == nil {
					return err
				}
				path, err := readInstancePath(ctx, pathField, rawPath)
				if err != nil || !slices.Equal(path, edit.Path) {
					return err
				}
				matching++
				var fields int
				var weight *float32
				var level *int32
				var stroke []Paint
				err = def.Visit(ctx, raw, func(field *kiwi.Field, raw []byte) error {
					fields++
					switch field.Name {
					case "strokeWeight":
						value, err := readScalar[float32](ctx, field, raw)
						weight = &value
						return err
					case "overrideLevel":
						value, err := readScalar[int32](ctx, field, raw)
						level = &value
						return err
					case "strokePaints":
						var err error
						stroke, err = readPaints(ctx, field, raw)
						return err
					}
					return nil
				})
				if fields == 2 && weight != nil && *weight == *edit.StrokeWeight {
					widths++
				}
				if fields == 3 && level != nil && *level == *edit.OverrideLevel && reflect.DeepEqual(stroke, edit.StrokePaints) {
					paints++
				}
				return err
			})
		})
	})
	return matching == 2 && widths == 1 && paints == 1, err
}
