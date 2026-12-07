package prepare

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"reflect"

	figcodec "github.com/godeps/gofig/codec"
)

// templateStageCodec 只编码本次转换中的组件模板。接口值保留 Go 类型，
// 使后续展开仍能区分 float32、float64、空值以及各种文字、路径和覆盖结构。
type templateStageCodec struct {
	types []reflect.Type
	ids   map[reflect.Type]uint64
	data  []byte
}

type occurrenceTemplate struct {
	Layer               map[string]any
	Placement           *stagedOccurrencePlacement
	RootSourceOverrides map[string]any
	RootPluginClaims    instancePluginClaims
}

func (c *templateStageCodec) encode(template occurrenceTemplate) ([]byte, error) {
	c.data = c.data[:0]
	if err := c.appendValue(reflect.ValueOf(template)); err != nil {
		return nil, err
	}
	return c.data, nil
}

func (c *templateStageCodec) appendLength(length int, isNil bool) {
	var size uint64
	if !isNil {
		size = uint64(length) + 1
	}
	c.data = binary.AppendUvarint(c.data, size)
}

func (c *templateStageCodec) appendValue(value reflect.Value) error {
	switch value.Kind() {
	case reflect.Interface:
		if value.IsNil() {
			c.data = append(c.data, 0)
			return nil
		}
		concrete := value.Elem()
		kind := concrete.Type()
		id := c.ids[kind]
		if id == 0 {
			if c.ids == nil {
				c.ids = make(map[reflect.Type]uint64)
			}
			c.types = append(c.types, kind)
			id = uint64(len(c.types))
			c.ids[kind] = id
		}
		c.data = binary.AppendUvarint(c.data, id)
		return c.appendValue(concrete)
	case reflect.Pointer:
		c.appendLength(0, value.IsNil())
		if !value.IsNil() {
			return c.appendValue(value.Elem())
		}
	case reflect.Map:
		if value.Type().Key().Kind() != reflect.String {
			return fmt.Errorf("组件模板含未支持的键类型 %s", value.Type().Key())
		}
		c.appendLength(value.Len(), value.IsNil())
		for entries := value.MapRange(); entries.Next(); {
			if err := c.appendValue(entries.Key()); err != nil {
				return err
			}
			if err := c.appendValue(entries.Value()); err != nil {
				return err
			}
		}
	case reflect.Slice, reflect.Array:
		if value.Kind() == reflect.Slice {
			c.appendLength(value.Len(), value.IsNil())
			if value.Type().Elem().Kind() == reflect.Uint8 {
				c.data = append(c.data, value.Bytes()...)
				return nil
			}
		}
		for i := 0; i < value.Len(); i++ {
			if err := c.appendValue(value.Index(i)); err != nil {
				return err
			}
		}
	case reflect.Struct:
		for i := 0; i < value.NumField(); i++ {
			if !value.Type().Field(i).IsExported() {
				return fmt.Errorf("组件模板含未导出的字段 %s.%s", value.Type(), value.Type().Field(i).Name)
			}
			if err := c.appendValue(value.Field(i)); err != nil {
				return err
			}
		}
	case reflect.String:
		c.data = binary.AppendUvarint(c.data, uint64(value.Len()))
		c.data = append(c.data, value.String()...)
	case reflect.Bool:
		var bit byte
		if value.Bool() {
			bit = 1
		}
		c.data = append(c.data, bit)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		c.data = binary.AppendVarint(c.data, value.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		c.data = binary.AppendUvarint(c.data, value.Uint())
	case reflect.Float32:
		c.data = binary.LittleEndian.AppendUint32(c.data, math.Float32bits(value.Convert(reflect.TypeFor[float32]()).Interface().(float32)))
	case reflect.Float64:
		c.data = binary.LittleEndian.AppendUint64(c.data, math.Float64bits(value.Float()))
	default:
		return fmt.Errorf("组件模板含未支持的值类型 %s", value.Type())
	}
	return nil
}

func (c *templateStageCodec) decode(data []byte) (occurrenceTemplate, error) {
	reader := templateStageReader{data: data, types: c.types}
	var result occurrenceTemplate
	reader.readValue(reflect.ValueOf(&result).Elem())
	if reader.invalid || len(reader.data) != 0 || result.Layer == nil {
		return occurrenceTemplate{}, errors.New("组件模板暂存记录无效")
	}
	return result, nil
}

type templateStageReader struct {
	data    []byte
	types   []reflect.Type
	invalid bool
}

func (r *templateStageReader) take(count uint64) []byte {
	if count > uint64(len(r.data)) {
		r.invalid = true
		return nil
	}
	value := r.data[:int(count)]
	r.data = r.data[int(count):]
	return value
}

func (r *templateStageReader) uint() uint64 {
	value, length := binary.Uvarint(r.data)
	if length <= 0 {
		r.invalid = true
		return 0
	}
	r.data = r.data[length:]
	return value
}

func (r *templateStageReader) readValue(value reflect.Value) {
	if r.invalid {
		return
	}
	kind := value.Type()
	switch kind.Kind() {
	case reflect.Interface:
		id := r.uint()
		if id == 0 {
			return
		}
		if id > uint64(len(r.types)) || !r.types[id-1].AssignableTo(kind) {
			r.invalid = true
			return
		}
		concrete := reflect.New(r.types[id-1]).Elem()
		r.readValue(concrete)
		value.Set(concrete)
	case reflect.Pointer:
		switch r.uint() {
		case 0:
		case 1:
			value.Set(reflect.New(kind.Elem()))
			r.readValue(value.Elem())
		default:
			r.invalid = true
		}
	case reflect.Map, reflect.Slice:
		size := r.uint()
		if size == 0 {
			return
		}
		count := size - 1
		if count > uint64(len(r.data)) {
			r.invalid = true
			return
		}
		if kind.Kind() == reflect.Map {
			value.Set(reflect.MakeMapWithSize(kind, int(count)))
			key, item := reflect.New(kind.Key()).Elem(), reflect.New(kind.Elem()).Elem()
			for range count {
				key.SetZero()
				item.SetZero()
				r.readValue(key)
				r.readValue(item)
				if r.invalid || value.MapIndex(key).IsValid() {
					r.invalid = true
					return
				}
				value.SetMapIndex(key, item)
			}
		} else if kind.Elem().Kind() == reflect.Uint8 {
			value.SetBytes(append(make([]byte, 0, int(count)), r.take(count)...))
		} else {
			value.Set(reflect.MakeSlice(kind, int(count), int(count)))
			r.readArray(value)
		}
	case reflect.Array:
		r.readArray(value)
	case reflect.Struct:
		for i := 0; i < kind.NumField() && !r.invalid; i++ {
			r.readValue(value.Field(i))
		}
	case reflect.String:
		value.SetString(string(r.take(r.uint())))
	case reflect.Bool:
		bits := r.take(1)
		if bits != nil {
			r.invalid = bits[0] > 1
			value.SetBool(bits[0] == 1)
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		num, length := binary.Varint(r.data)
		if length <= 0 || value.OverflowInt(num) {
			r.invalid = true
			return
		}
		r.data = r.data[length:]
		value.SetInt(num)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		num := r.uint()
		if value.OverflowUint(num) {
			r.invalid = true
			return
		}
		value.SetUint(num)
	case reflect.Float32:
		bits := r.take(4)
		if bits != nil {
			value.Set(reflect.ValueOf(math.Float32frombits(binary.LittleEndian.Uint32(bits))).Convert(kind))
		}
	case reflect.Float64:
		bits := r.take(8)
		if bits != nil {
			value.SetFloat(math.Float64frombits(binary.LittleEndian.Uint64(bits)))
		}
	}
}

func (r *templateStageReader) readArray(value reflect.Value) {
	for i := 0; i < value.Len() && !r.invalid; i++ {
		r.readValue(value.Index(i))
	}
}

// stagedOccurrencePlacement 只记录相对 FIG 源节点可能改变的属性。
// 轮廓缓存使用展开时的原始路径及双精度比例，后续放置才能从相同的操作码重算。
type stagedOccurrencePlacement struct {
	PlacedTextSize                                 *[2]float64
	Source, MainSymbol                             figcodec.ID
	Transform                                      [6]float32
	Width, Height                                  float32
	HasSize, Visible, ResizeToFit                  bool
	SizeLimits                                     [4]stagedSizeLimit
	Radius, CornerSmoothing                        float32
	CornerRadii                                    [4]float32
	CornerRadiiSet                                 [4]bool
	IndependentCorners, IndependentStrokeWeights   bool
	StrokeWeight                                   float32
	StrokeAlign, StrokeJoin                        string
	Stack                                          figcodec.StackLayoutState
	LayoutGrow                                     float32
	LayoutAlign                                    string
	LayoutAbsolute                                 bool
	Text, HorizontalConstraint, VerticalConstraint string
	SavedName, SavedFill, SavedStroke              bool
	PluginClaims                                   instancePluginClaims
	SourceOverrides, TextHyperlink                 map[string]any
	LayoutClaims                                   placedLayoutClaims
	OutlineSize                                    [2]float64
	AffineOrigin                                   *[2]float64
	SavedNetwork                                   *figcodec.VectorNetworkSource
	OutlineScale                                   float64
	Outlines                                       *instanceOutlines
}

type stagedSizeLimit struct {
	Value   float32
	Present bool
}

func stageSizeLimit(value *float32) stagedSizeLimit {
	if value == nil {
		return stagedSizeLimit{}
	}
	return stagedSizeLimit{Value: *value, Present: true}
}

func (limit stagedSizeLimit) restore() *float32 {
	if !limit.Present {
		return nil
	}
	return &limit.Value
}

func stagePlacement(placement materializedPlacement) stagedOccurrencePlacement {
	node := placement.node
	return stagedOccurrencePlacement{
		PlacedTextSize: placement.placedTextSize, Source: node.ID, MainSymbol: node.MainSymbol, Transform: node.Transform,
		Width: node.Width, Height: node.Height, HasSize: node.HasSize, Visible: node.Visible, ResizeToFit: node.ResizeToFit,
		SizeLimits: [4]stagedSizeLimit{
			stageSizeLimit(node.SizeLimits.MinWidth), stageSizeLimit(node.SizeLimits.MinHeight),
			stageSizeLimit(node.SizeLimits.MaxWidth), stageSizeLimit(node.SizeLimits.MaxHeight),
		},
		Radius: node.Radius, CornerSmoothing: node.CornerSmoothing, CornerRadii: node.CornerRadii, CornerRadiiSet: node.CornerRadiiSet,
		IndependentCorners: node.IndependentCorners, IndependentStrokeWeights: node.IndependentStrokeWeights,
		StrokeWeight: node.StrokeWeight, StrokeAlign: node.StrokeAlign, StrokeJoin: node.StrokeJoin,
		Stack: node.Stack.State(), LayoutGrow: node.LayoutGrow, LayoutAlign: node.LayoutAlign, LayoutAbsolute: node.LayoutAbsolute,
		Text: node.Text, HorizontalConstraint: node.HorizontalConstraint, VerticalConstraint: node.VerticalConstraint,
		PluginClaims: placement.pluginClaims,
		SavedName:    placement.savedName, SavedFill: placement.savedFill, SavedStroke: placement.savedStroke,
		SourceOverrides: placement.sourceOverrides, TextHyperlink: placement.textHyperlink, LayoutClaims: placement.layoutClaims, OutlineSize: placement.outlineSize,
		OutlineScale: placement.outlineScale, Outlines: placement.outlines, AffineOrigin: placement.affineOrigin, SavedNetwork: placement.savedNetwork,
	}
}

func (p stagedOccurrencePlacement) restore(document *figcodec.Document) (materializedPlacement, error) {
	node, found := document.Node(p.Source)
	if !found {
		return materializedPlacement{}, fmt.Errorf("缺少实例的源记录 %s", p.Source)
	}
	node.MainSymbol, node.Transform = p.MainSymbol, p.Transform
	node.Width, node.Height = p.Width, p.Height
	node.HasSize, node.Visible, node.ResizeToFit = p.HasSize, p.Visible, p.ResizeToFit
	node.SizeLimits = figcodec.SizeLimits{
		MinWidth: p.SizeLimits[0].restore(), MinHeight: p.SizeLimits[1].restore(),
		MaxWidth: p.SizeLimits[2].restore(), MaxHeight: p.SizeLimits[3].restore(),
	}
	node.Radius, node.CornerSmoothing, node.CornerRadii, node.CornerRadiiSet = p.Radius, p.CornerSmoothing, p.CornerRadii, p.CornerRadiiSet
	node.IndependentCorners, node.IndependentStrokeWeights = p.IndependentCorners, p.IndependentStrokeWeights
	node.StrokeWeight, node.StrokeAlign, node.StrokeJoin = p.StrokeWeight, p.StrokeAlign, p.StrokeJoin
	node.Stack, node.LayoutGrow, node.LayoutAlign, node.LayoutAbsolute = p.Stack.Layout(), p.LayoutGrow, p.LayoutAlign, p.LayoutAbsolute
	node.Text, node.HorizontalConstraint, node.VerticalConstraint = p.Text, p.HorizontalConstraint, p.VerticalConstraint
	return materializedPlacement{
		pluginClaims: p.PluginClaims, placedTextSize: p.PlacedTextSize,
		node: node, savedName: p.SavedName, savedFill: p.SavedFill, savedStroke: p.SavedStroke,
		sourceOverrides: p.SourceOverrides, textHyperlink: p.TextHyperlink, layoutClaims: p.LayoutClaims, outlineSize: p.OutlineSize, outlineScale: p.OutlineScale, outlines: p.Outlines, affineOrigin: p.AffineOrigin, savedNetwork: p.SavedNetwork,
	}, nil
}
