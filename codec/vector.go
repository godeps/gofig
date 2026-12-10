package codec

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"slices"

	"github.com/godeps/gofig/codec/kiwi"
)

// GeometryPath 指向 FIG 文档内已校验的路径操作码。Commands 与文档共用内存，调用方只读。
type GeometryPath struct {
	WindingRule    string
	Commands       []byte
	Style          uint32
	unknownWinding bool
}

// Geometry 返回该图层的填充或描边路径数据。
func (d *Document) Geometry(ctx context.Context, id ID, strokes bool) ([]GeometryPath, error) {
	if node := d.nodeRef(id); node != nil && node.Kind == "BOOLEAN_OPERATION" {
		fills, outlines, err := d.BooleanGeometry(ctx, id)
		if strokes {
			return outlines, err
		}
		return fills, err
	}
	paths, _, err := d.savedGeometry(ctx, id, strokes, false)
	return paths, err
}

func (d *Document) savedGeometry(ctx context.Context, id ID, strokes, strict bool) ([]GeometryPath, bool, error) {
	key := "fillGeometry"
	if strokes {
		key = "strokeGeometry"
	}
	var paths []GeometryPath
	var present bool
	err := d.VisitFields(ctx, id, func(field *kiwi.Field, raw []byte) error {
		if field.Name != key {
			return nil
		}
		var err error
		present = true
		paths, err = d.decodeGeometry(ctx, field, raw, strict)
		return err
	})
	return paths, present, err
}

func (d *Document) readGeometry(ctx context.Context, field *kiwi.Field, raw []byte) ([]GeometryPath, error) {
	return d.decodeGeometry(ctx, field, raw, false)
}

func (d *Document) decodeGeometry(ctx context.Context, field *kiwi.Field, raw []byte, strict bool) ([]GeometryPath, error) {
	paths := make([]GeometryPath, 0)
	err := field.VisitRecords(ctx, raw, func(def *kiwi.Definition, encoded []byte) error {
		if len(paths) >= 20_000 {
			return kiwi.ErrLimit
		}
		path, err := d.readGeometryPath(ctx, def, encoded, strict)
		if err != nil {
			return err
		}
		if len(path.Commands) != 0 {
			paths = append(paths, path)
		} else if strict {
			return fmt.Errorf("FIG 布尔轮廓记录缺少路径命令")
		}
		return nil
	})
	return paths, err
}

func (d *Document) readGeometryPath(ctx context.Context, def *kiwi.Definition, raw []byte, strict bool) (GeometryPath, error) {
	path := GeometryPath{WindingRule: "NONZERO"}
	err := def.Visit(ctx, raw, func(field *kiwi.Field, encoded []byte) error {
		switch field.Name {
		case "commandsBlob":
			index, err := readScalar[uint32](ctx, field, encoded)
			if err != nil {
				return err
			}
			if uint64(index) >= uint64(len(d.blobs)) {
				return fmt.Errorf("FIG 路径引用不存在的 Blob %d", index)
			}
			path.Commands = d.blobs[index]
		case "windingRule":
			mode, err := readEnum(ctx, field, encoded)
			if err != nil {
				return err
			}
			switch mode {
			case "NONZERO":
			case "ODD", "EVENODD":
				path.WindingRule = "EVENODD"
			default:
				if strict {
					return fmt.Errorf("未知 FIG 路径填充规则 %q", mode)
				}
				path.unknownWinding = true
			}
		case "styleID":
			id, err := readScalar[uint32](ctx, field, encoded)
			path.Style = id
			return err
		}
		return nil
	})
	if err != nil {
		return GeometryPath{}, err
	}
	return path, validatePath(ctx, path.Commands)
}

func validatePath(ctx context.Context, commands []byte) error {
	return visitPath(ctx, commands, nil)
}

// ScalePath 复制路径操作码并按轴缩放局部坐标，保持操作类型和源数据不变。
func ScalePath(ctx context.Context, commands []byte, x, y float64) ([]byte, error) {
	if math.IsNaN(x) || math.IsInf(x, 0) || math.IsNaN(y) || math.IsInf(y, 0) {
		return nil, fmt.Errorf("FIG 路径的缩放系数无效")
	}
	scale := [2]float64{x, y}
	return transformPath(ctx, commands, func(axis int, coord float32) float32 {
		return float32(float64(coord) * scale[axis])
	})
}

// TranslatePath 平移路径中的坐标，保持关闭子路径等操作码不变。
func TranslatePath(ctx context.Context, commands []byte, x, y float64) ([]byte, error) {
	if math.IsNaN(x) || math.IsInf(x, 0) || math.IsNaN(y) || math.IsInf(y, 0) {
		return nil, fmt.Errorf("FIG 路径的平移量无效")
	}
	offset := [2]float64{x, y}
	return transformPath(ctx, commands, func(axis int, coord float32) float32 {
		return float32(float64(coord) + offset[axis])
	})
}

// TransformPath 将路径坐标变换到同一图层空间，供需要固定图层着色器的字形轮廓使用。
func TransformPath(ctx context.Context, commands []byte, matrix [6]float32) ([]byte, error) {
	if slices.ContainsFunc(matrix[:], func(value float32) bool { return !finite(value) }) {
		return nil, fmt.Errorf("FIG 路径的仿射变换无效")
	}
	if len(commands) > 16<<20 {
		return nil, kiwi.ErrLimit
	}
	updated := slices.Clone(commands)
	var x float32
	var encodedX []byte
	err := visitPath(ctx, updated, func(axis int, coord float32, encoded []byte) error {
		if axis == 0 {
			x, encodedX = coord, encoded
			return nil
		}
		tx := float64(matrix[0])*float64(x) + float64(matrix[1])*float64(coord) + float64(matrix[2])
		ty := float64(matrix[3])*float64(x) + float64(matrix[4])*float64(coord) + float64(matrix[5])
		if math.IsNaN(tx) || math.IsInf(tx, 0) || math.IsNaN(ty) || math.IsInf(ty, 0) ||
			tx > 1e9 || tx < -1e9 || ty > 1e9 || ty < -1e9 {
			return fmt.Errorf("变换后 FIG 路径坐标超出有效范围")
		}
		binary.LittleEndian.PutUint32(encodedX, math.Float32bits(float32(tx)))
		binary.LittleEndian.PutUint32(encoded, math.Float32bits(float32(ty)))
		return nil
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

func transformPath(ctx context.Context, commands []byte, transform func(int, float32) float32) ([]byte, error) {
	if len(commands) > 16<<20 {
		return nil, kiwi.ErrLimit
	}
	updated := slices.Clone(commands)
	err := visitPath(ctx, updated, func(axis int, coord float32, encoded []byte) error {
		value := transform(axis, coord)
		if !finite(value) || value > 1e9 || value < -1e9 {
			return fmt.Errorf("变换后 FIG 路径坐标超出有效范围")
		}
		binary.LittleEndian.PutUint32(encoded, math.Float32bits(value))
		return nil
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// PathCoordinateBounds 返回路径全部坐标对的包围盒，包含贝塞尔控制点。
func PathCoordinateBounds(ctx context.Context, commands []byte) ([4]float64, bool, error) {
	bounds := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	err := visitPath(ctx, commands, func(axis int, coord float32, _ []byte) error {
		value := float64(coord)
		bounds[axis] = min(bounds[axis], value)
		bounds[axis+2] = max(bounds[axis+2], value)
		return nil
	})
	return bounds, !math.IsInf(bounds[0], 1), err
}

func visitPath(ctx context.Context, commands []byte, visit func(int, float32, []byte) error) error {
	if len(commands) > 16<<20 {
		return kiwi.ErrLimit
	}
	var count int
	for len(commands) != 0 {
		count++
		if count > 200_000 {
			return kiwi.ErrLimit
		}
		if count&1023 == 1 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		var floats int
		switch commands[0] {
		case 0:
		case 1, 2:
			floats = 2
		case 3:
			floats = 4
		case 4:
			floats = 6
		default:
			return fmt.Errorf("FIG 路径操作码 %d 无效", commands[0])
		}
		size := 1 + 4*floats
		if len(commands) < size {
			return fmt.Errorf("FIG 路径坐标数据不完整")
		}
		for i := 1; i < size; i += 4 {
			v := math.Float32frombits(binary.LittleEndian.Uint32(commands[i:]))
			if !finite(v) || v > 1e9 || v < -1e9 {
				return fmt.Errorf("FIG 路径坐标超出有效范围")
			}
			if visit != nil {
				if err := visit(((i-1)/4)%2, v, commands[i:]); err != nil {
					return err
				}
			}
		}
		commands = commands[size:]
	}
	return nil
}
