package codec

import (
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/godeps/gofig/codec/kiwi"
)

// SizeLimits 保存图层的可选轴限制。空指针表示该轴没有对应的限制。
type SizeLimits struct {
	MinWidth  *float32 `json:"minWidth,omitempty"`
	MinHeight *float32 `json:"minHeight,omitempty"`
	MaxWidth  *float32 `json:"maxWidth,omitempty"`
	MaxHeight *float32 `json:"maxHeight,omitempty"`
}

var sizeLimitRecords = [...]string{"minSize", "maxSize"}
var sizeLimitProperties = [...]string{"MIN_WIDTH", "MIN_HEIGHT", "MAX_WIDTH", "MAX_HEIGHT"}

// SizeLimitSourceField 返回尺寸限制绑定对应的 FIG 双轴字段。
func SizeLimitSourceField(property string) string {
	if axis := slices.Index(sizeLimitProperties[:], property); axis >= 0 {
		return sizeLimitRecords[axis/2]
	}
	return ""
}

func (s *SizeLimits) axes() [4]**float32 {
	return [4]**float32{&s.MinWidth, &s.MinHeight, &s.MaxWidth, &s.MaxHeight}
}

// AspectRatioTarget 保存锁定时的图层尺寸。零轴的锁保留在文件中，但不驱动布局。
type AspectRatioTarget struct {
	X float32 `json:"x"`
	Y float32 `json:"y"`
}

// SizingError 报告源尺寸记录中无法用原生布局表达的值。
func (n Node) SizingError() error {
	if n.invalidSizing != "" {
		return fmt.Errorf("FIG 图层 %s 的 %s 尺寸记录无效或未支持", n.ID, n.invalidSizing)
	}
	return nil
}

// EnforcedAspectRatio 返回实际参与计算的宽高比，零表示尺寸独立。
func (n Node) EnforcedAspectRatio() float64 {
	target := n.TargetAspectRatio
	if target == nil || target.X <= 0 || target.Y <= 0 || n.Kind == "TEXT" && n.TextFormat.AutoResize != "NONE" {
		return 0
	}
	return float64(target.X) / float64(target.Y)
}

func (s SizeLimits) clone() SizeLimits {
	for _, axis := range s.axes() {
		if *axis != nil {
			value := **axis
			*axis = &value
		}
	}
	return s
}

func (s SizeLimits) scaled(factor float32) SizeLimits {
	if factor != 1 {
		s = s.clone()
		for _, axis := range []*float32{s.MinWidth, s.MinHeight, s.MaxWidth, s.MaxHeight} {
			if axis != nil {
				*axis *= factor
			}
		}
	}
	return s
}

// Equal 比较两轴的有效限制，忽略指针身份。
func (s SizeLimits) Equal(other SizeLimits) bool {
	return sameDimension(s.MinWidth, other.MinWidth) && sameDimension(s.MinHeight, other.MinHeight) &&
		sameDimension(s.MaxWidth, other.MaxWidth) && sameDimension(s.MaxHeight, other.MaxHeight)
}

// InheritInstanceSizeLimits 逐条继承未声明的限制。空记录也是放置层的声明。
func InheritInstanceSizeLimits(placed, inherited SizeLimits, present map[string]bool) SizeLimits {
	if !present["minSize"] {
		placed.MinWidth, placed.MinHeight = inherited.MinWidth, inherited.MinHeight
	}
	if !present["maxSize"] {
		placed.MaxWidth, placed.MaxHeight = inherited.MaxWidth, inherited.MaxHeight
	}
	return placed
}

// ApplySizeLimits 将作者路径上的尺寸限制转换为该作用域的放置单位。
// 已保存的尺寸与派生缓存由几何放置规则处理。
func (edit InstanceEdit) ApplySizeLimits(limits SizeLimits, scale float32) (SizeLimits, error) {
	if edit.IsDerivedRecord() {
		return limits, nil
	}
	for _, field := range sizeLimitRecords {
		value, declared := edit.Presentation[field]
		if !declared {
			continue
		}
		maximum := field == "maxSize"
		axes, valid := optionalSizeLimits(value, maximum)
		for _, axis := range axes {
			if axis != nil {
				*axis *= scale
				valid = valid && finite(*axis)
			}
		}
		if !valid {
			return limits, fmt.Errorf("实例布局字段 %q 的尺寸限制无效", field)
		}
		if maximum {
			limits.MaxWidth, limits.MaxHeight = axes[0], axes[1]
		} else {
			limits.MinWidth, limits.MinHeight = axes[0], axes[1]
		}
	}
	return limits, nil
}

func optionalSizeLimits(value any, maximum bool) (axes [2]*float32, valid bool) {
	record, ok := value.(map[string]any)
	if !ok || len(record) > 1 {
		return axes, false
	}
	if len(record) == 0 {
		return axes, true
	}
	dimensions, ok := record["value"].(map[string]any)
	if !ok {
		return axes, false
	}
	for field, raw := range dimensions {
		number, ok := raw.(float32)
		if !ok || field != "x" && field != "y" {
			return axes, false
		}
		axis, valid := sizeLimitAxis(&number, maximum)
		if !valid {
			return axes, false
		}
		if field == "x" {
			axes[0] = axis
		} else {
			axes[1] = axis
		}
	}
	return axes, true
}

func sizeLimitAxis(axis *float32, maximum bool) (*float32, bool) {
	if axis == nil {
		return nil, true
	}
	value := float64(*axis)
	switch {
	case math.IsInf(value, 0), value == 0 && !maximum, value == -1 && maximum:
		return nil, true
	case math.IsNaN(value), value < 0:
		return nil, false
	default:
		return axis, true
	}
}

func readSizing(ctx context.Context, node *Node, field *kiwi.Field, raw []byte) error {
	var dimensions [2]*float32
	var hasValue, unknown bool
	err := visitRecord(ctx, field, raw, func(value *kiwi.Field, raw []byte) error {
		if value.Name != "value" {
			unknown = true
			return nil
		}
		hasValue = true
		return visitRecord(ctx, value, raw, func(axis *kiwi.Field, raw []byte) error {
			var idx int
			switch axis.Name {
			case "x":
				idx = 0
			case "y":
				idx = 1
			default:
				unknown = true
				return nil
			}
			dimension, err := readScalar[float32](ctx, axis, raw)
			dimensions[idx] = &dimension
			return err
		})
	})
	if err != nil {
		return err
	}
	valid := !unknown
	switch field.Name {
	case "minSize", "maxSize":
		isMax := field.Name == "maxSize"
		for i, axis := range dimensions {
			var ok bool
			dimensions[i], ok = sizeLimitAxis(axis, isMax)
			valid = valid && ok
		}
		if isMax {
			node.SizeLimits.MaxWidth, node.SizeLimits.MaxHeight = dimensions[0], dimensions[1]
		} else {
			node.SizeLimits.MinWidth, node.SizeLimits.MinHeight = dimensions[0], dimensions[1]
		}
	case "targetAspectRatio":
		if hasValue {
			x, y := dimensions[0], dimensions[1]
			if x == nil || y == nil || !finite(*x) || !finite(*y) {
				valid = false
			} else {
				node.TargetAspectRatio = &AspectRatioTarget{X: *x, Y: *y}
				valid = valid && *x >= 0 && *y >= 0
			}
		}
	}
	if !valid && node.invalidSizing == "" {
		node.invalidSizing = field.Name
	}
	return nil
}

// SetSizeLimits 写入两轴的可选最小和最大尺寸。
func (d *Document) SetSizeLimits(ctx context.Context, id ID, limits SizeLimits) error {
	node := d.mutableNode(id)
	if node == nil {
		return fmt.Errorf("FIG 图层不存在: %s", id)
	}
	if err := node.SizingError(); err != nil {
		return err
	}
	limits = limits.clone()
	values := make(map[string]any)
	if err := patchSizeLimit(values, "minSize", &limits.MinWidth, &limits.MinHeight, node.SizeLimits.MinWidth, node.SizeLimits.MinHeight, 0); err != nil {
		return err
	}
	if err := patchSizeLimit(values, "maxSize", &limits.MaxWidth, &limits.MaxHeight, node.SizeLimits.MaxWidth, node.SizeLimits.MaxHeight, float32(math.Inf(1))); err != nil {
		return err
	}
	if err := d.patchFields(ctx, node, values); err != nil {
		return err
	}
	node.SizeLimits = limits
	return nil
}

// SetTargetAspectRatio 写入锁定时的尺寸，空值解除宽高比锁定。
func (d *Document) SetTargetAspectRatio(ctx context.Context, id ID, target *AspectRatioTarget) error {
	node := d.mutableNode(id)
	if node == nil {
		return fmt.Errorf("FIG 图层不存在: %s", id)
	}
	if err := node.SizingError(); err != nil {
		return err
	}
	var value any
	if target == nil {
		if node.TargetAspectRatio == nil {
			return nil
		}
	} else {
		if !finite(target.X) || !finite(target.Y) || target.X < 0 || target.Y < 0 {
			return fmt.Errorf("FIG 图层 %s 的宽高比目标无效", id)
		}
		if node.TargetAspectRatio != nil && *node.TargetAspectRatio == *target {
			return nil
		}
		copy := *target
		target = &copy
		value = encodeOptionalSize(target.X, target.Y)
	}
	if err := d.patchFields(ctx, node, map[string]any{"targetAspectRatio": value}); err != nil {
		return err
	}
	node.TargetAspectRatio = target
	return nil
}

func patchSizeLimit(values map[string]any, name string, x, y **float32, oldX, oldY *float32, unset float32) error {
	for _, axis := range []**float32{x, y} {
		if *axis == nil {
			continue
		}
		value := **axis
		if value == unset {
			*axis = nil
		} else if !finite(value) || value < 0 {
			return fmt.Errorf("FIG %s 尺寸限制无效", name)
		}
	}
	if sameDimension(*x, oldX) && sameDimension(*y, oldY) {
		return nil
	}
	if *x == nil && *y == nil {
		values[name] = nil
		return nil
	}
	a, b := unset, unset
	if *x != nil {
		a = **x
	}
	if *y != nil {
		b = **y
	}
	values[name] = encodeOptionalSize(a, b)
	return nil
}

func sameDimension(a, b *float32) bool {
	return a == b || a != nil && b != nil && *a == *b
}

func encodeOptionalSize(x, y float32) map[string]any {
	return map[string]any{"value": map[string]any{"x": x, "y": y}}
}
