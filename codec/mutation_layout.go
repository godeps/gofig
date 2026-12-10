package codec

import (
	"context"
	"errors"
)

// SetStackFlow 保存布局方向，尚未启用自动布局的容器也可声明方向。
func (d *Document) SetStackFlow(ctx context.Context, id ID, flow string) error {
	node := d.mutableNode(id)
	if node == nil || node.Kind != "FRAME" && node.Kind != "SYMBOL" {
		return errors.New("布局流向需要原生容器")
	}
	if flow != "AUTO" && flow != "LTR" && flow != "RTL" {
		return errors.New("FIG 布局流向无效")
	}
	if flow == node.Stack.Flow || flow == "AUTO" && node.Stack.Flow == "" {
		return nil
	}
	raw := d.records[node.recordIndex]
	plugin, err := d.patchDirection(ctx, raw, "layoutDirection", flow)
	if err != nil {
		return err
	}
	next, err := d.node.Rewrite(ctx, raw, map[string][]byte{"pluginData": plugin})
	if err != nil {
		return err
	}
	if err := d.checkPlacedBooleanEdits(ctx, d.nodeRef(node.Parent)); err != nil {
		return err
	}
	d.records[node.recordIndex], d.edited = next, true
	node.Stack.Flow = flow
	d.invalidateBooleansAbove(node)
	return nil
}

// SetStackSizing 修改容器自身的主轴或交叉轴尺寸模式。
func (d *Document) SetStackSizing(ctx context.Context, id ID, primary, counter string) error {
	node := d.mutableNode(id)
	if node == nil || !node.autoLayout() || node.Kind != "FRAME" && node.Kind != "SYMBOL" {
		return errors.New("尺寸模式需要可编辑的自动布局容器")
	}
	values := make(map[string]any)
	if primary != node.Stack.PrimarySize {
		values["stackPrimarySizing"] = primary
	}
	if counter != node.Stack.CounterSize {
		values["stackCounterSizing"] = counter
	}
	if len(values) == 0 {
		return nil
	}
	if err := d.checkPlacedBooleanEdits(ctx, d.nodeRef(node.Parent)); err != nil {
		return err
	}
	if err := d.patchFields(ctx, node, values); err != nil {
		return err
	}
	node.Stack.PrimarySize, node.Stack.CounterSize = primary, counter
	d.invalidateBooleansAbove(node)
	return nil
}
