package codec

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"slices"
)

// HasFillOverride 报告区域是否声明了颜料列表或共享填充样式。空列表同样覆盖图层填充。
func (region VectorRegion) HasFillOverride() bool {
	return region.Paints != nil || len(region.FillStyle) != 0 && activeVectorStyleReference(region.FillStyle)
}

func activeVectorStyleReference(ref map[string]any) bool {
	if ref == nil {
		return false
	}
	guid, _ := ref["guid"].(map[string]any)
	id, _ := styleGUID(guid)
	return len(ref) != 1 || len(guid) != 2 || id != unsetVectorStyleGUID
}

var unsetVectorStyleGUID = ID{Session: math.MaxUint32, Local: math.MaxUint32}

// ResolveFillPathStyles 校验 VECTOR 填充路径的 styleID，并将仅在路径中声明的样式关联到对应区域。
// 调用方须持有可修改的路径和网络副本。成功后路径仅表示几何，填充声明统一保留在区域上。
func (network *VectorNetwork) ResolveFillPathStyles(paths []GeometryPath) error {
	aligned := network != nil && len(paths) == len(network.Regions)
	var regionStyles map[uint32]bool
	for i := range paths {
		id := paths[i].Style
		if id == 0 {
			continue
		}
		if network == nil {
			return fmt.Errorf("FIG 矢量填充路径 %d 引用 styleID %d，但缺少矢量网络", i, id)
		}
		style, err := vectorStyleAt(network.styles, id)
		if err != nil {
			return fmt.Errorf("FIG 矢量填充路径 %d: %w", i, err)
		}
		if activeVectorStyleReference(style.vertex.StrokeStyle) {
			return fmt.Errorf("FIG 矢量填充路径 %d 的 styleID %d 引用共享描边样式", i, id)
		}
		override := VectorRegion{Paints: style.fills, FillStyle: style.fillStyle, styleID: id}
		if aligned {
			region := &network.Regions[i]
			switch {
			case region.styleID == 0 && !region.HasFillOverride():
				// 区域缺省样式时，采用对应轮廓的样式。
				region.Paints, region.FillStyle, region.styleID = override.Paints, override.FillStyle, id
			case region.styleID != id && (region.HasFillOverride() || override.HasFillOverride()):
				return fmt.Errorf("FIG 矢量填充路径 %d 的 styleID %d 与区域 styleID %d 冲突", i, id, region.styleID)
			}
		} else if override.HasFillOverride() {
			// 轮廓可能省略空区域。仅在网络自身已经声明样式时允许按网络重建。
			if regionStyles == nil {
				regionStyles = make(map[uint32]bool, len(network.Regions))
				for _, region := range network.Regions {
					regionStyles[region.styleID] = true
				}
			}
			if !regionStyles[id] {
				return fmt.Errorf("FIG 矢量填充路径 %d 的 styleID %d 无法对应矢量区域", i, id)
			}
		}
		paths[i].Style = 0
	}
	return nil
}

// VectorRegionPaints 返回区域的有效颜料。nil 表示继承图层填充，空切片表示显式无填充。
// 返回的切片可修改，变量应在使用区域的图层或实例作用域中解析。
func (r *StyleResolver) VectorRegionPaints(ctx context.Context, region VectorRegion) ([]Paint, error) {
	if len(region.FillStyle) == 0 || !region.HasFillOverride() {
		return slices.Clone(region.Paints), nil
	}
	style, err := r.resolveStyle(ctx, region.FillStyle, "FILL")
	if err != nil {
		return nil, err
	}
	if _, found := style.Fields["fillPaints"]; found {
		return r.document.Fills(ctx, style.Node.ID)
	}
	// 缺失的共享定义可沿用随稿缓存的颜料。
	if region.Paints != nil {
		return slices.Clone(region.Paints), nil
	}
	return nil, fmt.Errorf("FIG 矢量区域 styleID %d 缺少共享填充样式及本地颜料", region.styleID)
}

// SavedVectorRegions returns the editable region styles when each region has its
// own archived outline in the same derived record. The coordinates come from
// those outlines, so their placement scale applies separately from the network.
func (edit InstanceEdit) SavedVectorRegions() (*VectorNetwork, error) {
	n := edit.VectorNetwork
	if n == nil {
		return nil, nil
	}
	if n.HasActiveStrokeStyles() || len(n.Regions) == 0 || len(edit.FillGeometry) != len(n.Regions) ||
		slices.ContainsFunc(edit.FillGeometry, func(path GeometryPath) bool { return len(path.Commands) == 0 }) {
		return nil, fmt.Errorf("实例的派生可编辑矢量网络缺少逐区域保存的填充轮廓或包含独立描边")
	}
	copy := *n
	copy.Regions = slices.Clone(n.Regions)
	return &copy, nil
}

// SavedVectorRegions validates inherited region correspondence at the final placement.
// A nested instance can repeat exactly the same four outlines without repeating its network.
func (o InstanceOccurrence) SavedVectorRegions() (*VectorNetwork, error) {
	for i := len(o.Edits) - 1; i >= 0; i-- {
		edit := o.Edits[i]
		if edit.VectorNetwork == nil {
			continue
		}
		if !slices.EqualFunc(edit.FillGeometry, o.FillOutline.Paths, func(a, b GeometryPath) bool {
			return a.WindingRule == b.WindingRule && a.Style == b.Style && a.unknownWinding == b.unknownWinding && bytes.Equal(a.Commands, b.Commands)
		}) {
			return nil, fmt.Errorf("派生矢量网络缺少匹配最后填充覆盖的区域")
		}
		return edit.SavedVectorRegions()
	}
	return nil, nil
}
