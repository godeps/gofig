package canvas

import (
	"slices"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
)

func nativeJSXFrameLike(node figcodec.Node) bool {
	return node.Kind == "FRAME" || node.Kind == "SECTION" || node.Kind == "SYMBOL"
}

func (e *nativeJSXExport) instance(node, parent figcodec.Node) error {
	s := e.session
	effective, err := s.doc.InstancePlacementRoot(s.ctx, node)
	if err != nil {
		return err
	}
	placed := e.rootJSXOccurrence(effective, node.Parent)
	if effective.Definition == (figcodec.ID{}) {
		appearance := effective.Layer
		appearance.Kind = "FRAME"
		if node.ID == e.root {
			e.rootName = appearance.Name
		}
		if err := e.elementProps("Frame", appearance, parent, placed); err != nil {
			return err
		}
		e.out.write(" />")
		return e.out.err
	}
	// JSX 没有插槽赋值表达式。展开实际放置后的子层，包含替换和清空后的内容。
	if len(s.doc.SceneSourceChildren(node)) != 0 || effective.SlotComponent {
		_, err := e.occurrenceSubtree(node.ID, node.ID.String(), parent)
		return err
	}
	master, _ := s.doc.Node(effective.Definition)
	appearance := effective.Layer
	// 实例根在 JSX 中只保存放置尺寸。主组件的布局由链接继承，不能在尚无子层的实例上重算。
	if !appearance.Stack.Equal(figcodec.ScaleInstancePlacement(master, effective.Scale).Stack) {
		e.warn("The JSX importer inherits component layout. Instance-specific root layout metadata is omitted.")
	}
	appearance.Stack = figcodec.StackLayout{}
	if err := e.elementProps("Instance", appearance, parent, placed); err != nil {
		return err
	}
	// 使用实际选择的主组件 ID，保留同一文档中的变体及同名组件身份。
	e.out.attr("of", effective.Definition.String())
	if err := e.instanceResetProps(appearance, master, placed); err != nil {
		return err
	}
	if err := e.instanceProperties(effective); err != nil {
		return err
	}
	geometry, err := s.doc.InstanceGeometry(s.ctx, node.ID)
	if err != nil {
		return err
	}
	if geometry.Scale != 1 {
		e.warn("Instance scale metadata is exported as the resolved root geometry.")
	}
	if err := e.instanceOverrides(geometry); err != nil {
		return err
	}
	err = s.doc.VisitFields(s.ctx, node.ID, func(field *kiwi.Field, raw []byte) error {
		if field.Name != "propsAreBubbled" {
			return nil
		}
		value, err := field.DecodeValue(s.ctx, raw, 1)
		if value == true {
			e.out.boolAttr("exposed", true)
		}
		return err
	})
	if err != nil {
		return err
	}
	e.out.write(" />")
	return e.out.err
}

func (e *nativeJSXExport) instanceResetProps(node, master figcodec.Node, placed *nativeJSXOccurrence) error {
	if node.Visible && !master.Visible {
		e.out.boolAttr("visible", true)
	}
	if node.Opacity == 1 && master.Opacity != 1 {
		e.out.numAttr("opacity", 1)
	}
	if node.Radius == 0 && master.Radius != 0 || node.IndependentCorners != master.IndependentCorners && master.IndependentCorners ||
		!node.Locked && master.Locked {
		e.warn("The JSX importer cannot clear inherited instance locking or corner settings.")
	}
	for _, stroke := range [...]bool{false, true} {
		layer := placed.layer
		ownPaint := layer.FillSource != master.ID || slices.ContainsFunc(layer.Edits, func(edit figcodec.InstanceEdit) bool {
			return edit.FillPaints != nil || edit.FillStyle != nil
		})
		if stroke {
			ownPaint = layer.StrokeSource != master.ID || slices.ContainsFunc(layer.Edits, func(edit figcodec.InstanceEdit) bool {
				return edit.StrokePaints != nil || edit.StrokeStyle != nil
			})
		}
		if !ownPaint {
			continue
		}
		paints, err := e.resolvedPaints(node.ID, stroke, placed)
		if err != nil {
			return err
		}
		if len(paints) != 0 {
			continue
		}
		inherited, err := e.styles.Paints(e.session.ctx, master.ID, stroke)
		if err != nil {
			return err
		}
		if len(inherited) != 0 {
			name := "fills"
			if stroke {
				name = "strokes"
			}
			e.out.literalAttr(name, []any{})
		}
	}
	return e.out.err
}

func (e *nativeJSXExport) instanceProperties(layer figcodec.InstanceOccurrence) error {
	s := e.session
	var overrides []any
	for _, edit := range layer.Edits {
		if !edit.IsDerivedRecord() {
			overrides = append(overrides, edit.ComponentAssignments...)
		}
	}
	values, err := s.doc.InstancePropertyBindings(s.ctx, layer.Layer.ID, layer.Definition, overrides)
	if err != nil || len(values) == 0 {
		return err
	}
	defs, err := s.doc.ComponentPropertiesForAuthoring(s.ctx, layer.Definition)
	if err != nil {
		return err
	}
	properties := make(map[string]any)
	for _, def := range defs {
		id, ok := figcodec.ComponentPropertyID(def["id"])
		value := values[id]
		if !ok || !value.Assigned || def["type"] == "VARIANT" {
			continue
		}
		actual, ok := value.Literal()
		if !ok {
			e.warn("Some instance properties cannot be written as static JSX assignments.")
			continue
		}
		if initial, found := figcodec.ReadComponentPropertyValue(def, "initialValue").Literal(); found && initial == actual && !figcodec.HasTextRuns(value.TextData) {
			continue
		}
		switch def["type"] {
		case "TEXT":
			if figcodec.HasTextRuns(value.TextData) {
				e.warn("Styled instance property assignments are exported as literal characters.")
			}
			properties[id.String()] = actual
		case "BOOL", "BOOLEAN":
			if value.Visible != nil {
				properties[id.String()] = *value.Visible
			}
		case "INSTANCE_SWAP":
			if value.Symbol != nil {
				properties[id.String()] = value.Symbol.String()
			}
		default:
			e.warn("Some instance properties cannot be written as static JSX assignments.")
		}
	}
	if len(properties) != 0 {
		e.out.literalAttr("properties", properties)
	}
	return e.out.err
}
