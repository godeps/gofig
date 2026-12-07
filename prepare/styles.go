package prepare

import (
	"context"
	"errors"
	"fmt"
	"math"

	figcodec "github.com/godeps/gofig/codec"
)

func clearedInstanceStyle(reference map[string]any) bool {
	guid, _ := reference["guid"].(map[string]any)
	return guid["sessionID"] == uint32(math.MaxUint32) && guid["localID"] == uint32(math.MaxUint32)
}

var sharedStyleReferences = [...]struct{ source, output, kind string }{
	{"styleIdForFill", "fillStyleId", "FILL"},
	{"styleIdForStrokeFill", "strokeStyleId", "FILL"},
	{"styleIdForText", "textStyleId", "TEXT"},
	{"styleIdForEffect", "effectStyleId", "EFFECT"},
	{"styleIdForGrid", "gridStyleId", "GRID"},
}

type stylePaintSources struct{ fill, stroke figcodec.ID }

func (p *sceneProjection) applyStyleReferences(ctx context.Context, node *figcodec.Node, raw map[string]any) (map[string]figcodec.ID, stylePaintSources, error) {
	sources := stylePaintSources{fill: node.ID, stroke: node.ID}
	var ids map[string]figcodec.ID
	for _, field := range sharedStyleReferences {
		ref, _ := raw[field.source].(map[string]any)
		id, ok, hasGUID, err := p.styleReference(ctx, ref)
		if err != nil {
			return nil, sources, err
		}
		if hasGUID {
			if ref["guid"] == nil {
				ref["guid"] = map[string]any{"sessionID": id.Session, "localID": id.Local}
			}
			if ids == nil {
				ids = make(map[string]figcodec.ID)
			}
			ids[field.output] = id
		}
		if !ok {
			continue
		}
		style, err := p.styles.Read(ctx, id)
		if err != nil {
			return nil, sources, err
		}
		if style.Kind != field.kind {
			continue
		}
		if style.Linked {
			return nil, sources, fmt.Errorf("%w: 样式 %s 引用另一套样式", ErrUnsupported, id)
		}
		if p.styleDeps == nil {
			p.styleDeps = make(map[figcodec.ID][]figcodec.ID)
		}
		p.styleDeps[node.ID] = append(p.styleDeps[node.ID], id)
		switch field.output {
		case "fillStyleId", "strokeStyleId":
			if fills, exists := style.Fields["fillPaints"]; exists {
				if field.output == "fillStyleId" {
					raw["fillPaints"], sources.fill = fills, id
				} else {
					raw["strokePaints"], sources.stroke = fills, id
				}
			}
		case "effectStyleId":
			if effects, exists := style.Fields["effects"]; exists {
				raw["effects"] = effects
			}
		case "gridStyleId":
			if grids, exists := style.Fields["layoutGrids"]; exists {
				raw["layoutGrids"] = grids
			}
		case "textStyleId":
			if style.Node.Kind == "TEXT" {
				applyTextStyle(node, raw, style)
			}
		}
	}
	return ids, sources, nil
}

func (p *sceneProjection) styleReference(ctx context.Context, ref map[string]any) (figcodec.ID, bool, bool, error) {
	if len(ref) == 0 {
		return figcodec.ID{}, false, false, nil
	}
	if p.styles == nil {
		p.styles = figcodec.NewStyleResolver(p.document)
	}
	id, found, exact, err := p.styles.Reference(ctx, ref)
	if errors.Is(err, figcodec.ErrDuplicateStyleAsset) {
		err = fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	return id, found, exact, err
}

func applyTextStyle(node *figcodec.Node, raw map[string]any, style figcodec.SharedStyle) {
	for _, field := range [...]string{"fontName", "fontSize", "lineHeight", "letterSpacing", "textCase"} {
		if value, exists := style.Fields[field]; exists {
			raw[field] = value
		}
	}
	*node = style.ApplyText(*node)
	raw["textDecoration"] = node.TextFormat.Decoration
}
