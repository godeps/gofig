package codec

import (
	"context"
	"fmt"
	"math"

	"github.com/godeps/gofig/codec/kiwi"
)

// EllipseArc 保存原生椭圆弧的弧度以及内半径占比。
type EllipseArc struct {
	Start float32 `json:"startingAngle"`
	End   float32 `json:"endingAngle"`
	Inner float32 `json:"innerRadius"`
}

func readNode(ctx context.Context, fields []kiwi.EncodedField) (*Node, bool, error) {
	return readNodeInto(ctx, fields, new(Node))
}

func readNodeInto(ctx context.Context, fields []kiwi.EncodedField, node *Node) (*Node, bool, error) {
	*node = Node{PointCount: 5, StarInnerRadius: .38, Visible: true, Opacity: 1, StrokeWeight: 1, StrokeAlign: "CENTER", StrokeJoin: "MITER",
		Transform: [6]float32{1, 0, 0, 0, 1, 0}}
	var hasID bool
	var phase string
	for _, field := range fields {
		if err := readNodeField(ctx, node, field, &hasID, &phase); err != nil {
			return nil, false, fmt.Errorf("读取 FIG 记录字段 %q: %w", field.Field.Name, err)
		}
	}
	if !hasID {
		return nil, false, nil
	}
	if node.Kind == "FRAME" {
		set, err := componentSetFields(ctx, fields)
		if err != nil {
			return nil, false, err
		}
		node.ComponentSet = set
	}
	if node.Kind == "BOOLEAN_OPERATION" && node.BooleanOperation == "" {
		node.BooleanOperation = "UNION"
	}
	node.ClipsContent = node.ClipsContent && !node.ResizeToFit
	if err := readStack(ctx, node, fields); err != nil {
		return nil, false, err
	}
	_, fallback := node.NativeFallbackKind()
	if node.Kind == "TEXT" || node.Kind == "TEXT_PATH" || node.Kind == "CODE_BLOCK" ||
		(node.Kind == "VECTOR" || fallback) && (node.FontFamily != "" || node.FontSize != 0 || node.Text != "") {
		var err error
		node.TextFormat, err = readTextFormat(ctx, node, fields)
		if err != nil {
			return nil, false, err
		}
		node.FontFeatures, err = readFontFeatures(ctx, fields)
		if err != nil {
			return nil, false, err
		}
	}
	return node, phase == "REMOVED", nil
}

func readNodeField(ctx context.Context, node *Node, item kiwi.EncodedField, hasID *bool, phase *string) error {
	field, raw := item.Field, item.Data
	var err error
	switch field.Name {
	case "guid":
		node.ID, err = readID(ctx, field, raw)
		*hasID = err == nil
	case "type":
		node.Kind, err = readEnum(ctx, field, raw)
	case "vectorData":
		node.HasVectorData = true
	case "count":
		var count uint32
		count, err = readScalar[uint32](ctx, field, raw)
		node.PointCount = min(max(count, 3), 60)
	case "starInnerScale":
		var ratio float32
		ratio, err = readScalar[float32](ctx, field, raw)
		if finite(ratio) {
			node.StarInnerRadius = min(max(ratio, 0), 1)
		}
	case "booleanOperation":
		var value kiwi.EnumValue
		value, err = readScalar[kiwi.EnumValue](ctx, field, raw)
		node.BooleanOperation = value.Name
		switch value.Name {
		case "":
			node.BooleanOperation = fmt.Sprintf("未知枚举 %d", value.ID)
		case "EXCLUDE":
			node.BooleanOperation = "XOR"
		}
	case "name":
		node.Name, err = readScalar[string](ctx, field, raw)
	case "phase":
		*phase, err = readEnum(ctx, field, raw)
	case "internalOnly":
		node.Internal, err = readScalar[bool](ctx, field, raw)
	case "visible":
		node.Visible, err = readScalar[bool](ctx, field, raw)
	case "locked":
		node.Locked, err = readScalar[bool](ctx, field, raw)
	case "mask":
		node.IsMask, err = readScalar[bool](ctx, field, raw)
	case "maskType":
		node.MaskType, err = readEnum(ctx, field, raw)
	case "frameMaskDisabled":
		var disabled bool
		disabled, err = readScalar[bool](ctx, field, raw)
		node.ClipsContent = !disabled
	case "resizeToFit":
		node.ResizeToFit, err = readScalar[bool](ctx, field, raw)
	case "isSlotContent":
		node.IsSlotContent, err = readScalar[bool](ctx, field, raw)
	case "backgroundColor":
		color, readErr := readColor(ctx, field, raw)
		node.Background, err = &color, readErr
	case "blendMode":
		node.BlendMode, err = readPaintEnum(ctx, field, raw)
	case "opacity":
		node.Opacity, err = readScalar[float32](ctx, field, raw)
	case "cornerRadius":
		node.Radius, err = readScalar[float32](ctx, field, raw)
		node.HasRadius = err == nil
	case "rectangleTopLeftCornerRadius", "rectangleTopRightCornerRadius", "rectangleBottomRightCornerRadius", "rectangleBottomLeftCornerRadius":
		for i, name := range cornerRadiusFields {
			if field.Name == name {
				node.CornerRadii[i], err = readScalar[float32](ctx, field, raw)
				node.CornerRadiiSet[i] = err == nil
				break
			}
		}
	case "rectangleCornerRadiiIndependent":
		node.IndependentCorners, err = readScalar[bool](ctx, field, raw)
	case "cornerSmoothing":
		node.CornerSmoothing, err = readScalar[float32](ctx, field, raw)
	case "arcData":
		arc := EllipseArc{End: 2 * math.Pi}
		err = visitRecord(ctx, field, raw, func(item *kiwi.Field, raw []byte) error {
			var value *float32
			switch item.Name {
			case "startingAngle":
				value = &arc.Start
			case "endingAngle":
				value = &arc.End
			case "innerRadius":
				value = &arc.Inner
			default:
				return nil
			}
			decoded, err := readScalar[float32](ctx, item, raw)
			*value = decoded
			return err
		})
		node.Arc = &arc
	case "strokeWeight":
		node.StrokeWeight, err = readScalar[float32](ctx, field, raw)
	case "strokeAlign":
		node.StrokeAlign, err = readEnum(ctx, field, raw)
	case "strokeJoin":
		node.StrokeJoin, err = readEnum(ctx, field, raw)
	case "borderStrokeWeightsIndependent":
		node.IndependentStrokeWeights, err = readScalar[bool](ctx, field, raw)
	case "fontVariations":
		node.HasFontAxes = len(raw) > 1
		if node.HasFontAxes {
			value, decodeErr := field.DecodeValue(ctx, raw, 65536)
			if decodeErr != nil {
				return decodeErr
			}
			rows, _ := value.([]any)
			node.FontAxes = ReadFontAxes(rows)
		}
	case "detachOpticalSizeFromFontSize":
		node.DetachedOpticalSize, err = readScalar[bool](ctx, field, raw)
	case "fontSize":
		node.FontSize, err = readScalar[float32](ctx, field, raw)
	case "paragraphSpacing":
		node.ParagraphSpacing, err = readScalar[float32](ctx, field, raw)
	case "paragraphIndent":
		node.ParagraphIndent, err = readScalar[float32](ctx, field, raw)
	case "listSpacing":
		node.ListSpacing, err = readScalar[float32](ctx, field, raw)
	case "hangingList":
		node.HangingList, err = readScalar[bool](ctx, field, raw)
	case "horizontalConstraint", "verticalConstraint":
		var mode string
		mode, err = readEnum(ctx, field, raw)
		switch mode {
		case "CENTER", "MAX", "STRETCH", "SCALE":
		default:
			mode = "MIN"
		}
		if field.Name == "horizontalConstraint" {
			node.HorizontalConstraint = mode
		} else {
			node.VerticalConstraint = mode
		}
	case "variableConsumptionMap", "parameterConsumptionMap":
		node.hasVariableBindings = true
	case "variableModeBySetMap":
		node.hasVariableModes = true
	case "parentIndex":
		err = readParent(ctx, node, field, raw)
	case "size":
		err = readSize(ctx, node, field, raw)
		node.HasSize = err == nil
	case "minSize", "maxSize", "targetAspectRatio":
		err = readSizing(ctx, node, field, raw)
	case "transform":
		err = readTransform(ctx, node, field, raw)
	case "textData":
		err = visitRecord(ctx, field, raw, func(field *kiwi.Field, raw []byte) error {
			if field.Name != "characters" {
				return nil
			}
			node.Text, err = readScalar[string](ctx, field, raw)
			return err
		})
	case "fontName":
		err = readFont(ctx, node, field, raw)
	case "symbolData":
		err = visitRecord(ctx, field, raw, func(field *kiwi.Field, raw []byte) error {
			if field.Name != "symbolID" {
				return nil
			}
			node.MainSymbol, err = readID(ctx, field, raw)
			node.HasSymbol = err == nil
			return err
		})
	case "overrideKey":
		var key ID
		key, err = readID(ctx, field, raw)
		if err == nil && key != (ID{Session: math.MaxUint32, Local: math.MaxUint32}) {
			node.OverrideKey = &key
		}
	}
	return err
}

func readParent(ctx context.Context, node *Node, field *kiwi.Field, raw []byte) error {
	return visitRecord(ctx, field, raw, func(field *kiwi.Field, raw []byte) error {
		var err error
		switch field.Name {
		case "guid":
			node.Parent, err = readID(ctx, field, raw)
			node.HasParent = err == nil
		case "position":
			node.Position, err = readScalar[string](ctx, field, raw)
		}
		return err
	})
}

func readID(ctx context.Context, field *kiwi.Field, raw []byte) (ID, error) {
	if def := field.RecordDefinition(); def != nil {
		return readGUID(ctx, def, raw)
	}
	return ID{}, fmt.Errorf("Kiwi 字段 %q 未使用 GUID 结构", field.Name)
}

func readGUID(ctx context.Context, def *kiwi.Definition, raw []byte) (ID, error) {
	if a, b, ok, err := def.ReadUintPair(ctx, raw, "sessionID", "localID"); ok {
		return ID{Session: a, Local: b}, err
	}
	var id ID
	err := def.Visit(ctx, raw, func(field *kiwi.Field, raw []byte) error {
		var err error
		switch field.Name {
		case "sessionID":
			id.Session, err = readScalar[uint32](ctx, field, raw)
		case "localID":
			id.Local, err = readScalar[uint32](ctx, field, raw)
		}
		return err
	})
	return id, err
}

func readSize(ctx context.Context, node *Node, field *kiwi.Field, raw []byte) error {
	var xy [2]float32
	if ok, err := field.RecordDefinition().ReadFloatTuple(ctx, raw, []string{"x", "y"}, xy[:]); ok {
		node.Width, node.Height = xy[0], xy[1]
		return err
	}
	return visitRecord(ctx, field, raw, func(field *kiwi.Field, raw []byte) error {
		var err error
		switch field.Name {
		case "x":
			node.Width, err = readScalar[float32](ctx, field, raw)
		case "y":
			node.Height, err = readScalar[float32](ctx, field, raw)
		}
		return err
	})
}

func readTransform(ctx context.Context, node *Node, field *kiwi.Field, raw []byte) error {
	transform, err := readMatrix(ctx, field, raw)
	node.Transform = transform
	return err
}

func readMatrix(ctx context.Context, field *kiwi.Field, raw []byte) ([6]float32, error) {
	fieldOrder := [...]string{"m00", "m01", "m02", "m10", "m11", "m12"}
	result := [6]float32{1, 0, 0, 0, 1, 0}
	if ok, err := field.RecordDefinition().ReadFloatTuple(ctx, raw, fieldOrder[:], result[:]); ok {
		return result, err
	}
	err := visitRecord(ctx, field, raw, func(field *kiwi.Field, raw []byte) error {
		for i, name := range fieldOrder {
			if field.Name == name {
				value, err := readScalar[float32](ctx, field, raw)
				result[i] = value
				return err
			}
		}
		return nil
	})
	return result, err
}

func readFont(ctx context.Context, node *Node, field *kiwi.Field, raw []byte) error {
	return visitRecord(ctx, field, raw, func(field *kiwi.Field, raw []byte) error {
		var err error
		switch field.Name {
		case "family":
			node.FontFamily, err = readScalar[string](ctx, field, raw)
		case "postscript":
			node.FontPostScript, err = readScalar[string](ctx, field, raw)
		case "style":
			node.FontStyle, err = readScalar[string](ctx, field, raw)
		}
		return err
	})
}

func visitRecord(ctx context.Context, field *kiwi.Field, raw []byte, visit func(*kiwi.Field, []byte) error) error {
	def := field.RecordDefinition()
	if def == nil {
		return fmt.Errorf("Kiwi 字段 %q 不是一条记录", field.Name)
	}
	return def.Visit(ctx, raw, visit)
}

func readEnum(ctx context.Context, field *kiwi.Field, raw []byte) (string, error) {
	value, err := readScalar[kiwi.EnumValue](ctx, field, raw)
	return value.Name, err
}

func readScalar[T any](ctx context.Context, field *kiwi.Field, raw []byte) (T, error) {
	return kiwi.ReadScalar[T](ctx, field, raw)
}

// NativeMaskSupported 表示当前画布支持该源图层的蒙版类型。
func (n Node) NativeMaskSupported() bool {
	return n.MaskType == "" || n.MaskType == "ALPHA" || n.MaskType == "LUMINANCE" || n.MaskType == "OUTLINE"
}

// InMaskSource 判断源图层是否属于蒙版自身或它的子树。
func (d *Document) InMaskSource(id ID) bool {
	for node := d.nodeRef(id); node != nil; node = d.nodeRef(node.Parent) {
		if node.IsMask {
			return true
		}
		if !node.HasParent {
			break
		}
	}
	return false
}
