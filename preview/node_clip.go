package preview

import (
	"context"
	"fmt"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/render"
)

// nodeClip 构造背景模糊和纹理效果的局部裁切，椭圆和矢量优先使用存档轮廓。
func (b *frameBuilder) nodeClip(ctx context.Context, node codec.Node, transform [6]float32, occurrence *codec.InstanceOccurrence) (render.Draw, error) {
	clip := shapeDraw(node, transform, render.BeginClip, nil)
	switch node.Kind {
	case "SHAPE_WITH_TEXT":
		generated, err := b.doc.GeneratedFrame(ctx, node.ID)
		if err != nil {
			return clip, err
		}
		kind, _ := generated.Fields["shapeWithTextType"].(string)
		clip.Encoded, _, err = jamShape(kind, node.Width, node.Height, node.Radius)
		return clip, err
	case "REGULAR_POLYGON", "STAR":
		path, err := node.PolygonOutline()
		clip.Encoded = path.Commands
		return clip, err
	case "ELLIPSE", "VECTOR", "BOOLEAN_OPERATION":
	default:
		return clip, nil
	}
	source, _ := b.doc.Node(node.ID)
	outline := codec.OccurrenceOutline{Source: node.ID, Scale: codec.GeometryScale([2]float32{source.Width, source.Height}, [2]float32{node.Width, node.Height})}
	if occurrence != nil {
		outline = occurrence.FillOutline
	}
	var err error
	if outline.Paths == nil {
		outline.Paths, err = b.doc.Geometry(ctx, outline.Source, false)
		if err != nil {
			return clip, err
		}
	}
	if len(outline.Paths) == 0 && node.Kind == "ELLIPSE" {
		clip.ClipOval = true
		if arc := node.Arc; arc != nil {
			clip.Arc = &render.EllipseArc{Start: arc.Start, End: arc.End, Inner: arc.Inner}
		}
		return clip, nil
	}
	if len(outline.Paths) == 0 && node.Kind == "VECTOR" {
		var network *codec.VectorNetwork
		if occurrence != nil {
			network, err = occurrence.SavedVectorRegions()
		}
		if network == nil && err == nil {
			network, err = b.doc.VectorNetwork(ctx, outline.Source)
		}
		if err != nil {
			return clip, err
		}
		if network != nil {
			outline.Paths, err = network.OutlinePaths(ctx, node.Radius)
			if err != nil {
				return clip, err
			}
		}
	}
	// CanvasKit 对单轮廓沿用其填充规则，对合并轮廓使用非零环绕规则。
	clip.EvenOdd = len(outline.Paths) == 1 && outline.Paths[0].WindingRule == "EVENODD"
	for _, path := range outline.Paths {
		if len(path.Commands) > 16<<20-len(clip.Encoded) {
			return clip, fmt.Errorf("FIG clip path exceeds 16 MiB")
		}
		commands, err := codec.ScalePath(ctx, path.Commands, outline.Scale[0], outline.Scale[1])
		if err != nil {
			return clip, err
		}
		if len(outline.Paths) == 1 {
			clip.Encoded = commands
		} else {
			clip.Encoded = append(clip.Encoded, commands...)
		}
	}
	if len(clip.Encoded) == 0 {
		clip.Width, clip.Height = 0, 0
	}
	return clip, nil
}
