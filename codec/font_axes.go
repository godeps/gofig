package codec

import (
	"encoding/binary"
	"errors"
	"slices"
)

var errArchivedFontAxes = errors.New("文字的可变字体轴缺少可用于当前内容的原始字形")

// ArchivedFontLayoutError identifies font state that requires the original glyph positions.
func (n Node) ArchivedFontLayoutError() error {
	if n.HasFontAxes {
		return errArchivedFontAxes
	}
	if n.DetachedOpticalSize {
		return ErrDetachedOpticalLayout
	}
	return nil
}

// NamedOpticalFace identifies a detached optical size that can be shaped from
// an exact named instance of the installed font. Explicit axes need their own coordinates.
func (n Node) NamedOpticalFace() string {
	if n.DetachedOpticalSize && (!n.HasFontAxes || len(n.FontAxes) > 0) {
		return n.FontPostScript
	}
	return ""
}

// KnownSavedFontAxes validates the recorded coordinates supported by the archived glyph path.
func KnownSavedFontAxes(axes []any) bool {
	if len(axes) == 0 || len(axes) > 2 {
		return false
	}
	var weight, optical bool
	for _, item := range axes {
		axis, _ := item.(map[string]any)
		for key := range axis {
			if key != "axisName" && key != "axisTag" && key != "value" {
				return false
			}
		}
		tag, ok := axis["axisTag"].(uint32)
		value, hasValue := axis["value"].(float32)
		if !ok || !hasValue || !finite(value) || value <= 0 {
			return false
		}
		switch tag {
		case 0x77676874: // wght
			if weight || value > 1000 {
				return false
			}
			weight = true
		case 0x6f70737a: // opsz
			if optical {
				return false
			}
			optical = true
		default:
			return false
		}
	}
	return true
}

// FontAxis 保存一条 OpenType 变体轴的四字节标签和设计坐标。
type FontAxis struct {
	Tag   uint32
	Value float32
}

// ReadFontAxes 读取有效的显式轴。未知但格式合法的标签由实际字体决定是否采用。
func ReadFontAxes(rows []any) []FontAxis {
	if len(rows) > 64 {
		return nil
	}
	axes := make([]FontAxis, 0, len(rows))
	for _, raw := range rows {
		row, _ := raw.(map[string]any)
		tag, ok := row["axisTag"].(uint32)
		value, valid := row["value"].(float32)
		var name [4]byte
		binary.BigEndian.PutUint32(name[:], tag)
		if !ok || !valid || !finite(value) || slices.ContainsFunc(name[:], func(b byte) bool { return b < 32 || b > 126 }) {
			return nil
		}
		if i := slices.IndexFunc(axes, func(axis FontAxis) bool { return axis.Tag == tag }); i >= 0 {
			axes[i].Value = value
		} else {
			axes = append(axes, FontAxis{Tag: tag, Value: value})
		}
	}
	return axes
}
