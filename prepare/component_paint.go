package prepare

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
)

func (p *sceneProjection) projectInstancePaints(ctx context.Context, layer map[string]any, node figcodec.Node, root figcodec.ID,
	override figcodec.InstanceEdit) (paintClaims, styleClaims []preparedEntry, err error) {
	if override.FillPaints == nil && override.StrokePaints == nil && override.FillStyle == nil && override.StrokeStyle == nil {
		return nil, nil, nil
	}
	source := node
	fills, strokes := override.FillPaints, override.StrokePaints
	if override.FillStyle != nil || override.StrokeStyle != nil {
		archived := node.ID
		view, _ := layer["id"].(string)
		if id, parseErr := figcodec.ParseID(view); parseErr == nil {
			node.ID = id
		}
		raw := map[string]any{"styleIdForFill": maps.Clone(override.FillStyle), "styleIdForStrokeFill": maps.Clone(override.StrokeStyle)}
		ids, sources, err := p.applyStyleReferences(ctx, &node, raw)
		if err != nil {
			return nil, nil, err
		}
		for _, field := range []struct {
			ref           map[string]any
			key, category string
			source        figcodec.ID
			paints        *[]figcodec.Paint
			later, alone  bool
		}{
			{override.FillStyle, "fillStyleId", "fills", sources.fill, &fills, override.FillAfterStyle, override.FillStyleOnly},
			{override.StrokeStyle, "strokeStyleId", "strokes", sources.stroke, &strokes, override.StrokeAfterStyle, override.StrokeStyleOnly},
		} {
			if field.ref == nil {
				continue
			}
			layer[field.key] = nil
			if id, found := ids[field.key]; found {
				layer[field.key] = id.String()
			}
			styleClaims = append(styleClaims, preparedEntry{field.key, layer[field.key]})
			if field.source != node.ID && !field.later {
				*field.paints, err = p.document.Fills(ctx, field.source)
			} else if !field.later && (field.alone || *field.paints == nil) && clearedInstanceStyle(field.ref) {
				*field.paints, err = p.paintsBeforeStyleOverride(ctx, archived, field.category == "fills")
				if *field.paints == nil {
					layer[field.category] = []map[string]any{}
				}
			}
			if err != nil {
				return nil, nil, err
			}
		}
	}
	effectiveFills, effectiveStrokes := slices.Clone(fills), slices.Clone(strokes)
	resolved, err := p.resolvePaints(ctx, root, effectiveFills, effectiveStrokes)
	if err != nil {
		return nil, nil, err
	}
	if p.nativeBlock == "" {
		// 实例与普通图层共享已解析的纯色颜料。仅在实际绘制的颜料或轮廓超出能力时回退。
		for _, paint := range effectiveFills {
			if !paint.Visible || paint.Opacity <= 0 {
				continue
			}
			if paint.Bound || requiresPaintBlend(paint) {
				p.nativeBlock = fmt.Sprintf("图层 %s 的实例填充 %s 的颜料或混合模式 %q", source.ID, paint.Kind, paint.BlendMode)
				break
			}
			switch paint.Kind {
			case "SOLID", "NOISE", "CUSTOM":
			case "IMAGE", "PATTERN", "GRADIENT_LINEAR", "GRADIENT_RADIAL", "GRADIENT_ANGULAR", "GRADIENT_DIAMOND":
				// 使用真实形状、裁切和资源验证实例图片与渐变在该放置处的有效绘制。
				reason := fmt.Sprintf("图层 %s 的实例填充 %s", source.ID, paint.Kind)
				if err := p.checkPlacedDrawing(ctx, root, reason); err != nil {
					return nil, nil, err
				}
			default:
				p.nativeBlock = fmt.Sprintf("图层 %s 的实例填充类型 %s", source.ID, paint.Kind)
			}
			if p.nativeBlock != "" {
				break
			}
		}
		if p.nativeBlock == "" && source.HasStrokeWidth() && hasVisiblePaint(effectiveStrokes) {
			if err := p.checkNativeStroke(ctx, source, effectiveStrokes); err != nil {
				// The placed layer can have a different paint and its own saved outline.
				if err := p.checkPlacedDrawing(ctx, root, fmt.Sprintf("图层 %s 的放置描边（%v）", source.ID, err)); err != nil {
					return nil, nil, err
				}
			}
		}
	}
	previous, _ := layer["boundVariables"].(map[string]string)
	bindings := make(map[string]string, len(previous)+len(resolved))
	maps.Copy(bindings, previous)
	var bindingClaim bool
	// A later bare style clear changes the visible paints. The earlier explicit
	// paint and its aliases remain owned until a later declaration replaces them.
	for _, row := range []struct {
		category        string
		explicit, shown []figcodec.Paint
		bareClear       bool
	}{
		{"fills", override.FillPaints, fills, override.FillStyleOnly && !override.FillAfterStyle && clearedInstanceStyle(override.FillStyle)},
		{"strokes", override.StrokePaints, strokes, override.StrokeStyleOnly && !override.StrokeAfterStyle && clearedInstanceStyle(override.StrokeStyle)},
	} {
		if !row.bareClear || row.explicit == nil {
			continue
		}
		if row.shown == nil {
			// Nothing on the source completed this later clear. Keep the earlier
			// paint values in the owner's edit without applying them to the layer.
			archived := slices.Clone(row.explicit)
			for i := range archived {
				archived[i].Bound = false
			}
			var values []map[string]any
			var err error
			if row.category == "fills" {
				values, err = p.projectPaints(archived)
			} else {
				cap, _ := layer["strokeCap"].(string)
				pattern, _ := layer["dashPattern"].([]any)
				weight, ok := layer["strokeWeight"].(float64)
				if !ok || p.nativeOnly {
					weight = float64(node.StrokeWeight)
				}
				values, err = p.projectStrokes(archived, node, weight, projectionFields{strokeCap: cap, dashPattern: pattern})
			}
			if err != nil {
				return nil, nil, err
			}
			paintClaims = append(paintClaims, preparedEntry{row.category, values})
		}
		for i, paint := range row.explicit {
			for field, ref := range paintColorReferences(row.category, i, paint) {
				var id any
				if ref.GUID != nil {
					id = ref.GUID.String()
				}
				paintClaims = append(paintClaims, preparedEntry{"boundVariables/" + field, id})
				bindingClaim = true
			}
		}
	}
	if fills != nil {
		projected, err := p.projectPaints(effectiveFills)
		if err != nil {
			return nil, nil, fmt.Errorf("图层 %s 的实例填充: %w", source.ID, err)
		}
		layer["fills"] = projected
		paintClaims = append(paintClaims, preparedEntry{"fills", savedInstancePaints(projected, fills, effectiveFills)})
		var declared bool
		paintClaims, declared = replacePaintBindings(paintClaims, bindings, resolved, "fills", fills)
		bindingClaim = bindingClaim || declared
	}
	if strokes != nil {
		cap, _ := layer["strokeCap"].(string)
		pattern, _ := layer["dashPattern"].([]any)
		weight := float64(node.StrokeWeight)
		if saved, ok := layer["strokeWeight"].(float64); ok && !p.nativeOnly {
			weight = saved
		}
		projected, err := p.projectStrokes(effectiveStrokes, node, weight, projectionFields{strokeCap: cap, dashPattern: pattern})
		if err != nil {
			return nil, nil, err
		}
		layer["strokes"] = projected
		paintClaims = append(paintClaims, preparedEntry{"strokes", savedInstancePaints(projected, strokes, effectiveStrokes)})
		var declared bool
		paintClaims, declared = replacePaintBindings(paintClaims, bindings, resolved, "strokes", strokes)
		bindingClaim = bindingClaim || declared
	}
	if fills != nil || strokes != nil {
		layer["boundVariables"] = bindings
	}
	if bindingClaim {
		paintClaims = append(paintClaims, preparedEntry{"boundVariables", true})
	}
	return paintClaims, styleClaims, nil
}

// 清除实例样式后，按该图层的原始记录恢复原有颜料与变量。
func (p *sceneProjection) paintsBeforeStyleOverride(ctx context.Context, node figcodec.ID, fill bool) ([]figcodec.Paint, error) {
	fieldName, read := "styleIdForStrokeFill", p.document.Strokes
	if fill {
		fieldName, read = "styleIdForFill", p.document.Fills
	}
	var reference map[string]any
	if err := p.document.VisitFields(ctx, node, func(field *kiwi.Field, raw []byte) error {
		if field.Name != fieldName {
			return nil
		}
		value, err := field.DecodeValue(ctx, raw, 1024)
		reference, _ = value.(map[string]any)
		return err
	}); err != nil {
		return nil, err
	}
	id, found, _, err := p.styleReference(ctx, reference)
	if err != nil {
		return nil, err
	}
	if found {
		style, err := p.styles.Read(ctx, id)
		if err != nil {
			return nil, err
		}
		if _, paints := style.Fields["fillPaints"]; style.Kind == "FILL" && paints {
			return p.document.Fills(ctx, id)
		}
	}
	return read(ctx, node)
}

// 实例覆盖保留稿件保存的颜料，当前显示使用变量解析后的颜色。
func savedInstancePaints(projected []map[string]any, saved, effective []figcodec.Paint) []map[string]any {
	var claims []map[string]any
	for i, paint := range saved {
		gradientChanged := paint.StopBindings && paint.Gradient != nil && effective[i].Gradient != nil &&
			!slices.Equal(paint.Gradient.Stops, effective[i].Gradient.Stops)
		if paint.Color == effective[i].Color && paint.Opacity == effective[i].Opacity && !gradientChanged {
			continue
		}
		if claims == nil {
			claims = slices.Clone(projected)
		}
		claim := maps.Clone(projected[i])
		claim["color"], claim["opacity"] = projectPaintColor(paint.Color), float64(paint.Opacity)
		if gradientChanged {
			claim["gradientStops"] = projectGradientStops(paint.Gradient)
		}
		claims[i] = claim
	}
	if claims == nil {
		return projected
	}
	return claims
}

func replacePaintBindings(claims []preparedEntry, bindings, resolved map[string]string, category string, paints []figcodec.Paint) ([]preparedEntry, bool) {
	prefix := category + "/"
	for key := range bindings {
		if strings.HasPrefix(key, prefix) {
			delete(bindings, key)
		}
	}
	var declared bool
	for i, paint := range paints {
		for key := range paintColorReferences(category, i, paint) {
			var value any
			if id, found := resolved[key]; found {
				bindings[key], value = id, id
			}
			claims = append(claims, preparedEntry{"boundVariables/" + key, value})
			declared = true
		}
	}
	return claims, declared
}

func inheritInstancePaintBindings(layer, source map[string]any, category string) {
	placed, _ := layer["boundVariables"].(map[string]string)
	inherited, _ := source["boundVariables"].(map[string]string)
	if len(placed) == 0 && len(inherited) == 0 {
		return
	}
	prefix := category + "/"
	bindings := make(map[string]string, len(placed)+len(inherited))
	for key, value := range placed {
		if !strings.HasPrefix(key, prefix) {
			bindings[key] = value
		}
	}
	for key, value := range inherited {
		if strings.HasPrefix(key, prefix) {
			bindings[key] = value
		}
	}
	layer["boundVariables"] = bindings
}

func (p *sceneProjection) projectInstanceStroke(layer map[string]any, node figcodec.Node, override figcodec.InstanceEdit, rootScale float32) []preparedEntry {
	var claims []preparedEntry
	if override.StrokeWeight != nil {
		claims = append(claims, preparedEntry{"strokeWeight", layer["strokeWeight"]})
	}
	if override.StrokeAlign != nil {
		layer["strokeAlign"] = node.StrokeAlign
		claims = append(claims, preparedEntry{"strokeAlign", layer["strokeAlign"]})
	}
	if override.DashPattern != nil {
		layer["dashPattern"] = override.DashPattern
		claims = append(claims, preparedEntry{"dashPattern", override.DashPattern})
	}
	for _, field := range []struct {
		key   string
		value *string
	}{{"strokeCap", override.StrokeCap}, {"strokeJoin", override.StrokeJoin}} {
		if field.value != nil {
			layer[field.key] = *field.value
			claims = append(claims, preparedEntry{field.key, *field.value})
		}
	}
	if override.StrokeMiterLimit != nil {
		layer["strokeMiterLimit"] = *override.StrokeMiterLimit
		claims = append(claims, preparedEntry{"strokeMiterLimit", *override.StrokeMiterLimit})
	}
	for i, key := range [...]string{"borderTopWeight", "borderRightWeight", "borderBottomWeight", "borderLeftWeight"} {
		if width := override.BorderWidths[i]; width != nil {
			value := float64(*width) * float64(rootScale)
			if rootScale != 1 {
				record, _ := layer["source"].(sourceRecord)
				switch saved := record.FIG.RawNodeFields[key].(type) {
				case float32:
					value = float64(saved)
				case float64:
					value = saved
				}
			}
			layer[key] = value
			claims = append(claims, preparedEntry{key, layer[key]})
		}
	}
	if override.SeparateBorder != nil {
		layer["independentStrokeWeights"] = *override.SeparateBorder
		claims = append(claims, preparedEntry{"independentStrokeWeights", *override.SeparateBorder})
	}
	if strokes, ok := layer["strokes"].([]map[string]any); ok && (override.StrokeWeight != nil || override.StrokeAlign != nil ||
		override.DashPattern != nil || override.StrokeCap != nil || override.StrokeJoin != nil) {
		placed := make([]map[string]any, len(strokes))
		for i, stroke := range strokes {
			placed[i] = maps.Clone(stroke)
			if override.StrokeWeight != nil {
				placed[i]["weight"] = layer["strokeWeight"]
			}
			if override.StrokeAlign != nil {
				placed[i]["align"] = node.StrokeAlign
			}
			if override.DashPattern != nil {
				placed[i]["dashPattern"] = override.DashPattern
			}
			if override.StrokeCap != nil {
				placed[i]["cap"] = *override.StrokeCap
			}
			if override.StrokeJoin != nil {
				placed[i]["join"] = *override.StrokeJoin
			}
		}
		layer["strokes"] = placed
	}
	return claims
}
