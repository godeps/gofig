package figadapter

import (
	"bytes"
	"context"
	"errors"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
	"github.com/godeps/gofig/design"
)

// Only canonical literal network and geometry records are independently
// admitted. All other vector blobs remain in source-preserving mode.
func importNativeVector(ctx context.Context, source *codec.Document, n codec.Node, target *design.Node) ([]uint32, error) {
	network, err := source.VectorNetwork(ctx, n.ID)
	if err != nil {
		return nil, err
	}
	if network == nil || network.SourceSize != (codec.VectorPoint{X: float64(n.Width), Y: float64(n.Height)}) || len(network.Regions) != 1 {
		return nil, errors.New("unsupported vector reference size or regions")
	}
	v := design.Vector{Width: n.Width, Height: n.Height, Winding: network.Regions[0].WindingRule, Loops: network.Regions[0].Loops}
	point := func(p codec.VectorPoint) design.VectorPoint {
		return design.VectorPoint{X: float32(p.X), Y: float32(p.Y)}
	}
	for _, p := range network.Vertices {
		if p.StrokeStyle != nil || p.StrokeCap != "" || p.StrokeJoin != "" || p.CornerRadius != nil || p.HandleMirroring != "" && p.HandleMirroring != "NONE" {
			return nil, errors.New("unmapped vector vertex style")
		}
		v.Vertices = append(v.Vertices, point(p.VectorPoint))
	}
	for _, e := range network.Segments {
		if e.StrokeStyle != nil {
			return nil, errors.New("unmapped vector edge style")
		}
		v.Edges = append(v.Edges, design.VectorEdge{Start: e.Start, End: e.End, TangentStart: point(e.TangentStart), TangentEnd: point(e.TangentEnd)})
	}
	if err = target.SetVector(v); err != nil {
		return nil, err
	}
	expected, paths, err := codec.AuthoredVectorGeometry(ctx, v.CodecNetwork(n.Width, n.Height))
	if err != nil {
		return nil, err
	}
	raw, ok := source.Blob(network.SourceBlob)
	if !ok || !bytes.Equal(raw, expected) {
		return nil, errors.New("vector network is not canonical literal geometry")
	}
	used := []uint32{network.SourceBlob}
	count := 0
	err = source.VisitFields(ctx, n.ID, func(f *kiwi.Field, raw []byte) error {
		switch f.Name {
		case "vectorData":
			def := f.RecordDefinition()
			if def == nil {
				return errors.New("missing vector record definition")
			}
			return def.Visit(ctx, raw, func(field *kiwi.Field, data []byte) error {
				switch field.Name {
				case "vectorNetworkBlob":
					return nil
				case "normalizedSize":
					d := field.RecordDefinition()
					if d == nil {
						return errors.New("invalid reference size")
					}
					return d.Visit(ctx, data, func(sub *kiwi.Field, _ []byte) error {
						if sub.Name != "x" && sub.Name != "y" {
							return errors.New("unmapped size field")
						}
						return nil
					})
				default:
					return errors.New("unmapped vector data field")
				}
			})
		case "fillGeometry":
			return f.VisitRecords(ctx, raw, func(def *kiwi.Definition, data []byte) error {
				if count >= len(paths) {
					return errors.New("extra vector geometry")
				}
				var index uint32
				var found bool
				rule := "NONZERO"
				err := def.Visit(ctx, data, func(sub *kiwi.Field, b []byte) error {
					switch sub.Name {
					case "commandsBlob":
						var e error
						index, e = kiwi.ReadScalar[uint32](ctx, sub, b)
						found = true
						return e
					case "windingRule":
						val, e := kiwi.ReadScalar[kiwi.EnumValue](ctx, sub, b)
						if e != nil {
							return e
						}
						switch val.Name {
						case "ODD", "EVENODD":
							rule = "EVENODD"
						case "NONZERO":
						default:
							return errors.New("unmapped winding rule")
						}
						return nil
					default:
						return errors.New("unmapped geometry field")
					}
				})
				if err != nil {
					return err
				}
				blob, ok := source.Blob(index)
				if !found || !ok || rule != paths[count].WindingRule || !bytes.Equal(blob, paths[count].Commands) {
					return errors.New("stored vector outline differs from network")
				}
				used = append(used, index)
				count++
				return nil
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if count != len(paths) {
		return nil, errors.New("missing canonical vector fill geometry")
	}
	return used, nil
}
