package codec

import (
	"context"
	"fmt"

	"github.com/godeps/gofig/codec/kiwi"
)

// MissingComponentError 表示实例引用的主组件在当前 FIG 的活动记录中缺失。
// Source 记录原放置的证据。错误文本只带图层标识。
type MissingComponentError struct {
	Instance ID
	Target   ID
	Source   InstanceSource
	cause    error
}

// Error 返回可用于预览和兼容性反馈的依赖标识。
func (e *MissingComponentError) Error() string {
	return fmt.Sprintf("FIG 实例 %s 的主组件 %s 不存在", e.Instance, e.Target)
}

// Unwrap 返回读取源证据时遇到的错误。
func (e *MissingComponentError) Unwrap() error { return e.cause }

// InstanceSource 描述放置记录中实际保存的字段。覆盖数组保持原顺序和原路径。
// 原始字段的完整编码可通过 Document.VisitFields 读取。
type InstanceSource struct {
	Instance   ID
	MainSymbol ID
	Size       *[2]float32
	Overrides  []InstanceSourceEdit
	Derived    []InstanceSourceEdit
}

// InstanceSourceEdit 描述一条保存的覆盖或派生记录，不推断目标图层和有效外观。
type InstanceSourceEdit struct {
	Path        []ID
	Fields      []string
	Size        *[2]float32
	Text        *string
	FillStyle   *ID
	TextStyle   *ID
	Replacement *ID
}

// InstanceSource 读取实例源证据，无需展开主组件或解释未支持的展示字段。
func (d *Document) InstanceSource(ctx context.Context, id ID) (InstanceSource, error) {
	node := d.nodeRef(id)
	if node == nil || node.Kind != "INSTANCE" || !node.HasSymbol {
		return InstanceSource{}, fmt.Errorf("FIG 实例 %s 缺少有效的主组件引用", id)
	}
	source := InstanceSource{Instance: id, MainSymbol: node.MainSymbol}
	if node.HasSize {
		source.Size = &[2]float32{node.Width, node.Height}
	}
	budget := 4 << 20
	read := func(field *kiwi.Field, raw []byte, rows *[]InstanceSourceEdit) error {
		// 完整记录保留在文档中。诊断的额外分配按源字段字节和条数限制。
		budget -= len(raw)
		if budget < 0 {
			return kiwi.ErrLimit
		}
		return field.VisitRecords(ctx, raw, func(def *kiwi.Definition, raw []byte) error {
			if len(*rows) >= 20_000 {
				return kiwi.ErrLimit
			}
			var row InstanceSourceEdit
			if err := def.Visit(ctx, raw, func(field *kiwi.Field, raw []byte) error {
				return row.readField(ctx, field, raw)
			}); err != nil {
				return err
			}
			*rows = append(*rows, row)
			return nil
		})
	}
	err := d.VisitFields(ctx, id, func(field *kiwi.Field, raw []byte) error {
		switch field.Name {
		case "symbolData":
			return visitRecord(ctx, field, raw, func(field *kiwi.Field, raw []byte) error {
				if field.Name == "symbolOverrides" {
					return read(field, raw, &source.Overrides)
				}
				return nil
			})
		case "derivedSymbolData":
			return read(field, raw, &source.Derived)
		default:
			return nil
		}
	})
	return source, err
}

func (e *InstanceSourceEdit) readField(ctx context.Context, field *kiwi.Field, raw []byte) error {
	e.Fields = append(e.Fields, field.Name)
	switch field.Name {
	case "guidPath":
		var err error
		e.Path, err = readInstancePath(ctx, field, raw)
		return err
	case "size":
		var node Node
		err := readSize(ctx, &node, field, raw)
		e.Size = &[2]float32{node.Width, node.Height}
		return err
	case "overriddenSymbolID":
		id, err := readID(ctx, field, raw)
		e.Replacement = &id
		return err
	case "textData":
		return visitRecord(ctx, field, raw, func(field *kiwi.Field, raw []byte) error {
			if field.Name != "characters" {
				return nil
			}
			text, err := readScalar[string](ctx, field, raw)
			e.Text = &text
			return err
		})
	case "styleIdForFill", "styleIdForText":
		name := field.Name
		return visitRecord(ctx, field, raw, func(field *kiwi.Field, raw []byte) error {
			if field.Name != "guid" {
				return nil
			}
			id, err := readID(ctx, field, raw)
			if name == "styleIdForFill" {
				e.FillStyle = &id
			} else {
				e.TextStyle = &id
			}
			return err
		})
	default:
		return nil
	}
}

// CheckInstanceDependency 诊断原始主组件引用确实缺少活动记录的实例。
// 其余引用或覆盖的有效性由实际的展开操作检查。
func (d *Document) CheckInstanceDependency(ctx context.Context, id ID) error {
	if node := d.nodeRef(id); node != nil && node.Kind == "INSTANCE" && node.HasSymbol && d.nodeRef(node.MainSymbol) == nil {
		return d.missingComponent(ctx, id, node.MainSymbol)
	}
	return nil
}

func (d *Document) missingComponent(ctx context.Context, instance, target ID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	source, err := d.InstanceSource(ctx, instance)
	if canceled := ctx.Err(); canceled != nil {
		return canceled
	}
	return &MissingComponentError{Instance: instance, Target: target, Source: source, cause: err}
}
