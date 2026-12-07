package codec

import (
	"fmt"
	"maps"
	"math"
	"slices"
)

// WithSwapLimitEvidence 核对换版作用域中重复保存的新主组件尺寸限制。
// 保留放置的作者值，派生记录只证明同一份快照的几何来自新主组件。
func (edit InstanceEdit) WithSwapLimitEvidence(override InstanceEdit, snapshot InstanceLayoutSnapshot,
	replacement SizeLimits, replacementScale, cacheScale float32) InstanceEdit {
	if snapshot.Version != 1 || edit.Size == nil || len(edit.Presentation) == 0 {
		return edit
	}
	replacement = replacement.scaled(replacementScale)
	for i, field := range [...]string{"minSize", "maxSize"} {
		if _, explicit := override.Presentation[field]; !explicit {
			edit.swapLimitMatches[i] = matchesPlacedSizeLimits(replacement, field, edit.Presentation[field], cacheScale)
		}
	}
	return edit
}

// WithSwapLayoutEvidence recognizes geometry cached for the replacement master.
// A space-between variant can cache that master's gap while retaining a different
// authored placement gap. The placed children already carry their source positions.
func (edit InstanceEdit) WithSwapLayoutEvidence(override InstanceEdit, snapshot InstanceLayoutSnapshot,
	replacement Node, placed StackLayout, replacementScale, cacheScale float32) InstanceEdit {
	edit = edit.WithSwapLimitEvidence(override, snapshot, replacement.SizeLimits, replacementScale, cacheScale)
	gap, ok := edit.CachedPresentation["stackSpacing"].(float32)
	if snapshot.Version == 1 && edit.Size != nil && ok && replacement.Kind == "SYMBOL" &&
		replacement.autoLayout() && replacement.Stack.Justify == "SPACE_BETWEEN" {
		edit.swapGapMatches = sameCachedDistance(gap*cacheScale, replacement.Stack.Gap*replacementScale)
	}
	// Different stack axes make the replacement master's padding cache and
	// the preserved source placement's authored padding independently visible.
	if snapshot.Version == 1 && edit.Size != nil && override.Replacement != nil && *override.Replacement == replacement.ID &&
		replacement.Kind == "SYMBOL" && replacement.autoLayout() && (placed.Direction == "VERTICAL" || placed.Direction == "HORIZONTAL") && placed.Direction != replacement.Stack.Direction {
		for i, field := range stackDistanceFields {
			value, ok := edit.CachedPresentation[field].(float32)
			_, explicit := override.StackDistances[field]
			edit.swapPaddingMatches[i] = ok && !explicit && sameCachedDistance(value*cacheScale, replacement.Stack.Padding[i]*replacementScale)
		}
	}
	return edit
}

var stackDistanceFields = [...]string{"stackVerticalPadding", "stackPaddingRight", "stackPaddingBottom", "stackHorizontalPadding"}

func matchingCachedSide(field string, matches [4]bool) bool {
	i := slices.Index(stackDistanceFields[:], field)
	return i >= 0 && matches[i]
}

func isCachedPresentation(field string) bool {
	switch field {
	case "strokeWeight", "miterLimit", "dashPattern", "cornerRadius", "cornerSmoothing",
		"stackSpacing", "stackCounterSpacing", "stackPadding", "stackChildPrimaryGrow",
		"gridRowGap", "gridColumnGap", "listSpacing", "paragraphIndent", "paragraphSpacing":
		return true
	}
	return slices.Contains(cornerRadiusFields[:], field) || slices.Contains(strokeSideFields[:], field) ||
		slices.Contains(stackDistanceFields[:], field)
}

func checkCachedPresentationValue(field string, value any) error {
	if field == "dashPattern" {
		if rows, ok := value.([]any); ok && !slices.ContainsFunc(rows, func(value any) bool {
			size, ok := value.(float32)
			return !ok || !strokeLength(size)
		}) {
			return nil
		}
	} else if number, ok := value.(float32); ok && finite(number) {
		switch field {
		case "stackSpacing", "stackCounterSpacing", "paragraphIndent":
			return nil
		case "cornerSmoothing":
			if number >= 0 && number <= 1 {
				return nil
			}
		default:
			if strokeLength(number) {
				return nil
			}
		}
	}
	return fmt.Errorf("FIG 实例派生字段 %q 数值无效", field)
}

// CheckDerivedPresentation 校验派生快照里不属于 applyDerivedEntry 的字段。
// 快照使用所属实例的放置空间。源属性和显式覆盖已先转换到最终绘制空间。
func (edit InstanceEdit) CheckDerivedPresentation(node Node, claim InstanceEdit, outerScale float32, strokeVisible bool, stroke *StrokeShape) error {
	return edit.checkDerivedPresentation(node, []InstanceEdit{claim}, outerScale, strokeVisible, stroke, validPlacedVectorStroke(edit.StrokeGeometry))
}

func (edit InstanceEdit) checkDerivedPresentation(node Node, claims []InstanceEdit, outerScale float32, strokeVisible bool, stroke *StrokeShape, placedStroke bool) error {
	for _, field := range slices.Sorted(maps.Keys(edit.CachedPresentation)) {
		value := edit.CachedPresentation[field]
		if err := checkCachedPresentationValue(field, value); err != nil {
			return err
		}
		// The saved contour paints this stroke. Figma also caches the width of
		// the unscaled source icon here after a nested component swap.
		if field == "strokeWeight" && placedStroke && node.Kind == "VECTOR" && node.StrokeAlign == "CENTER" &&
			node.StrokeWeight > 0 && value.(float32) > 0 && stroke != nil && validPlacedVectorStroke(stroke.Outlines) &&
			len(stroke.Dashes) == 0 && stroke.Sides == nil {
			continue
		}
		if field == "stackSpacing" && edit.swapGapMatches || matchingCachedSide(field, edit.swapPaddingMatches) {
			continue
		}
		if !hasPresentationClaim(claims, field) && !redundantDerivedField(field, value, node, claims, outerScale, strokeVisible, stroke) {
			return fmt.Errorf("实例派生字段 %q 与有效展示或布局不同", field)
		}
	}
	for _, field := range slices.Sorted(maps.Keys(edit.Presentation)) {
		if IsInactiveGridSetting(node.Stack.Direction, field, edit.Presentation[field]) {
			continue
		}
		if field == "minSize" || field == "maxSize" {
			if field == "minSize" && edit.swapLimitMatches[0] || field == "maxSize" && edit.swapLimitMatches[1] ||
				matchesPlacedSizeLimits(node.SizeLimits, field, edit.Presentation[field], outerScale) {
				continue
			}
		}
		if field == "targetAspectRatio" && matchesPlacedAspectRatio(node, edit.Presentation[field]) {
			continue
		}
		return fmt.Errorf("实例派生字段 %q 尚未支持", field)
	}
	return nil
}

// 派生尺寸沿用其所属放置的单位和源轴的缺省哨兵。
func matchesPlacedSizeLimits(limits SizeLimits, field string, value any, scale float32) bool {
	record, _ := value.(map[string]any)
	axes, _ := record["value"].(map[string]any)
	// 派生记录必须保存两个轴，缺失轴不能视为明确的无约束哨兵。
	if len(axes) != 2 {
		return false
	}
	maximum := field == "maxSize"
	saved, valid := optionalSizeLimits(value, maximum)
	if !valid {
		return false
	}
	effective := [2]*float32{limits.MinWidth, limits.MinHeight}
	if maximum {
		effective = [2]*float32{limits.MaxWidth, limits.MaxHeight}
	}
	for i, axis := range saved {
		if (axis == nil) != (effective[i] == nil) {
			return false
		}
		if axis != nil && !sameCachedDistance(*axis*scale, *effective[i]) {
			return false
		}
	}
	return true
}

func redundantDerivedField(field string, value any, node Node, claims []InstanceEdit, outerScale float32, strokeVisible bool, stroke *StrokeShape) bool {
	same := func(effective float32) bool {
		return sameCachedDistance(value.(float32)*outerScale, effective)
	}
	switch field {
	case "strokeWeight":
		return !strokeVisible && node.Stack.unsupportedReflow == "" || same(node.StrokeWeight)
	case "cornerRadius":
		return same(node.Radius)
	case "cornerSmoothing":
		return value == node.CornerSmoothing
	case "miterLimit":
		if !strokeVisible || node.StrokeJoin == "ROUND" || node.StrokeJoin == "BEVEL" {
			return true
		}
		if stroke == nil {
			return false
		}
		if stroke.MiterLimit == nil {
			// FIG 与原生中心线采用相同的缺省尖角限制。
			return value == float32(4)
		}
		return value == *stroke.MiterLimit
	case "dashPattern":
		if !strokeVisible {
			return true
		}

		if stroke == nil {
			return false
		}
		pattern, err := scaledDashPattern(value.([]any), outerScale)
		effective, effectiveErr := normalizeDashPattern(stroke.Dashes)
		return err == nil && effectiveErr == nil && slices.EqualFunc(pattern, effective, sameCachedDistance)
	case "stackSpacing":
		return !node.autoLayout() || same(node.Stack.Gap)
	case "stackCounterSpacing":
		return !node.autoLayout() || same(node.Stack.CrossGap)
	case "stackPadding":
		if !node.autoLayout() {
			return true
		}
		for i, padding := range node.Stack.Padding {
			if !node.Stack.paddingSet[i] && !hasPresentationClaim(claims, stackDistanceFields[i]) && !same(padding) {
				return false
			}
		}
		return true
	case "stackChildPrimaryGrow":
		return value == node.LayoutGrow
	case "gridRowGap", "gridColumnGap":
		return node.Stack.Direction != "GRID"
	case "paragraphIndent":
		return node.Kind != "TEXT" && node.Kind != "TEXT_PATH" || value == float32(0) && node.ParagraphIndent == 0
	case "paragraphSpacing":
		return node.Kind != "TEXT" && node.Kind != "TEXT_PATH" || value == float32(0) && node.ParagraphSpacing == 0
	case "listSpacing":
		return node.Kind != "TEXT" && node.Kind != "TEXT_PATH" || value == float32(0) && node.ListSpacing == 0
	}
	if i := slices.Index(stackDistanceFields[:], field); i >= 0 {
		return !node.autoLayout() || same(node.Stack.Padding[i])
	}
	if i := slices.Index(cornerRadiusFields[:], field); i >= 0 {
		return !node.IndependentCorners || same(node.ResolvedCornerRadii()[i])
	}
	if i := slices.Index(strokeSideFields[:], field); i >= 0 {
		return !node.IndependentStrokeWeights ||
			!strokeVisible && node.Stack.unsupportedReflow == "" || stroke != nil && stroke.Sides != nil && same(stroke.Sides[i])
	}
	return false
}

func hasPresentationClaim(claims []InstanceEdit, field string) bool {
	return slices.ContainsFunc(claims, func(claim InstanceEdit) bool {
		switch field {
		case "strokeWeight":
			return claim.StrokeWeight != nil
		case "cornerRadius":
			return claim.CornerRadius != nil
		case "cornerSmoothing":
			return claim.CornerSmoothing != nil
		case "miterLimit":
			return claim.StrokeMiterLimit != nil
		case "dashPattern":
			return claim.DashPattern != nil
		}
		if i := slices.Index(cornerRadiusFields[:], field); i >= 0 {
			return claim.CornerRadii[i] != nil
		}
		if i := slices.Index(strokeSideFields[:], field); i >= 0 {
			return claim.BorderWidths[i] != nil
		}
		_, declared := claim.StackDistances[field]
		return declared
	})
}

func sameCachedDistance(saved, effective float32) bool {
	if saved == effective {
		return true
	}
	if !finite(saved) || !finite(effective) || saved == 0 || effective == 0 || (saved < 0) != (effective < 0) {
		return false
	}
	// Figma 将每级保存距离舍入为 float32，允许最后两位的运算舍入差。
	a, b := math.Float32bits(saved), math.Float32bits(effective)
	return max(a, b)-min(a, b) <= 4
}
