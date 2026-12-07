package preview

import (
	"context"
	"fmt"
	"slices"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/render"
)

// FigJam stores the visual children inside their owning record. Draw those slots in
// template order without inserting them into the editable source tree.
func (b *frameBuilder) drawGeneratedFrame(ctx context.Context, owner codec.Node, transform [6]float32, occurrence *codec.InstanceOccurrence, scope *codec.VariableScope) error {
	if occurrence != nil && (len(occurrence.Edits) != 0 || occurrence.Scale != 1) {
		return fmt.Errorf("FigJam virtual layers inside an overridden component require placement layout")
	}
	g, err := b.doc.GeneratedFrame(ctx, owner.ID)
	if err != nil {
		return err
	}
	kind, _ := g.Fields["shapeWithTextType"].(string)
	if owner.Kind == "CONNECTOR" {
		return b.drawJamConnector(ctx, owner, transform, g, scope)
	}
	bg := g.Slots[0]
	back, err := b.doc.GeneratedNode(ctx, owner.ID, bg, "RECTANGLE")
	if err != nil {
		return err
	}
	back.Width, back.Height = owner.Width, owner.Height
	if owner.Kind == "STICKY" {
		kind = "SQUARE"
	}
	if err := b.drawJamSurface(ctx, back, transform, bg, kind, scope); err != nil {
		return err
	}
	slots := []uint32{1}
	if owner.Kind == "STICKY" {
		slots = append(slots, 2)
	}
	for _, id := range slots {
		slot := g.Slots[id]
		label, err := b.doc.GeneratedNode(ctx, owner.ID, slot, "TEXT")
		if err != nil {
			return err
		}
		if !label.Visible || label.Text == "" {
			continue
		}
		if slot.Record()["transform"] == nil {
			if owner.Kind == "STICKY" {
				scale := float32(1)
				if authorSize, ok := g.Slots[2].Authored["fontSize"].(float32); ok {
					scale = authorSize / 12
				}
				pad := 20 * scale
				label.Transform[2], label.Transform[5] = pad, pad
				if !label.HasSize {
					label.Width = max(0, owner.Width-2*pad)
					label.TextFormat.AutoResize = "HEIGHT"
					label, err = b.layout.measureJamLabel(ctx, label, slot)
					if err != nil {
						return err
					}
				}
				if id == 2 {
					label.Transform[5] = max(pad, owner.Height-pad-label.Height)
				}
			} else {
				box := jamLabelBox(kind, owner.Width, owner.Height)
				if !label.HasSize {
					label.Width = box.Width
					label.TextFormat.AutoResize = "HEIGHT"
					label, err = b.layout.measureJamLabel(ctx, label, slot)
					if err != nil {
						return err
					}
				}
				label.Transform[2], label.Transform[5] = box.X, box.Y+(box.Height-label.Height)/2
			}
		}
		if err := b.drawJamLabel(ctx, label, multiply(transform, label.Transform), slot, scope); err != nil {
			return err
		}
	}
	return nil
}

func (b *frameBuilder) jamPaints(ctx context.Context, owner codec.ID, slot codec.GeneratedSlot, stroke bool, scope *codec.VariableScope) ([]codec.Paint, error) {
	key, ref := "fillPaints", "styleIdForFill"
	if stroke {
		key, ref = "strokePaints", "styleIdForStrokeFill"
	}
	values, _ := slot.Authored[key].([]any)
	paints, err := b.doc.DecodePaintPayload(ctx, values)
	if err != nil {
		return nil, err
	}
	reference, _ := slot.Authored[ref].(map[string]any)
	if reference != nil {
		edit := codec.InstanceEdit{FillPaints: paints, FillStyle: reference, StrokePaints: paints, StrokeStyle: reference}
		paints, err = b.styles.OccurrencePaints(ctx, codec.InstanceOccurrence{Layer: codec.Node{ID: owner}, FillSource: owner, StrokeSource: owner, Edits: []codec.InstanceEdit{edit}}, stroke)
		if err != nil {
			return nil, err
		}
	}
	err = b.resolvePaintVariables(ctx, owner, paints, scope)
	return paints, err
}

func (b *frameBuilder) drawJamSurface(ctx context.Context, n codec.Node, transform [6]float32, slot codec.GeneratedSlot, kind string, scope *codec.VariableScope) error {
	fills, err := b.jamPaints(ctx, n.ID, slot, false, scope)
	if err != nil {
		return err
	}
	strokes, err := b.jamPaints(ctx, n.ID, slot, true, scope)
	if err != nil {
		return err
	}
	shape := render.Draw{Op: render.Path, Transform: transform, Width: n.Width, Height: n.Height}
	// An archived outline is authoritative only at the dimensions which produced it.
	size, _ := slot.Derived["size"].(map[string]any)
	same := size["x"] == n.Width && size["y"] == n.Height
	var fillPaths, strokePaths []codec.GeometryPath
	if same {
		fillPaths, err = b.doc.GeneratedGeometry(ctx, slot, false)
		if err != nil {
			return err
		}
		strokePaths, err = b.doc.GeneratedGeometry(ctx, slot, true)
		if err != nil {
			return err
		}
	}
	var outline, details jamPath
	if len(fillPaths) == 0 || (len(strokePaths) == 0 && slices.ContainsFunc(strokes, visiblePaint)) {
		outline, details, err = jamShape(kind, n.Width, n.Height, n.Radius)
		if err != nil {
			return err
		}
		if len(fillPaths) == 0 {
			fillPaths = []codec.GeometryPath{{Commands: outline}}
		}
	}
	if err := b.drawVectorPaints(ctx, n.ID, shape, fills, fillPaths, [2]float64{1, 1}); err != nil {
		return err
	}
	if !n.HasStrokeWidth() || !slices.ContainsFunc(strokes, visiblePaint) {
		return nil
	}
	shape.ShadowStroke = true
	if len(strokePaths) != 0 {
		return b.drawVectorPaints(ctx, n.ID, shape, strokes, strokePaths, [2]float64{1, 1})
	}
	shape.Encoded = outline
	if n.StrokeAlign == "INSIDE" || n.StrokeAlign == "OUTSIDE" {
		b.frame.Draws = append(b.frame.Draws, render.Draw{Op: render.BeginClip, Transform: transform, Encoded: outline, ClipOutside: n.StrokeAlign == "OUTSIDE"})
	}
	drawNode := n
	drawNode.StrokeAlign = "CENTER"
	if n.StrokeAlign == "INSIDE" || n.StrokeAlign == "OUTSIDE" {
		drawNode.StrokeWeight *= 2
	}
	err = b.drawStrokeCenterline(drawNode, shape, strokes, codec.StrokeShape{})
	if n.StrokeAlign == "INSIDE" || n.StrokeAlign == "OUTSIDE" {
		b.frame.Draws = append(b.frame.Draws, endGroup)
	}
	if err != nil || len(details) == 0 {
		return err
	}
	shape.Encoded = details
	drawNode.StrokeWeight = n.StrokeWeight
	return b.drawStrokeCenterline(drawNode, shape, strokes, codec.StrokeShape{})
}

func (b *frameBuilder) drawJamLabel(ctx context.Context, n codec.Node, transform [6]float32, slot codec.GeneratedSlot, scope *codec.VariableScope) error {
	if err := b.drawJamLabelText(ctx, n, transform, slot, scope); err != nil || !n.HasStrokeWidth() {
		return err
	}
	paints, err := b.jamPaints(ctx, n.ID, slot, true, scope)
	if err != nil || len(paints) == 0 {
		return err
	}
	box := render.Draw{Op: render.Rectangle, Transform: transform, Width: n.Width, Height: n.Height}
	return b.drawStrokeCenterline(n, box, paints, codec.StrokeShape{})
}

func (b *frameBuilder) drawJamLabelText(ctx context.Context, n codec.Node, transform [6]float32, slot codec.GeneratedSlot, scope *codec.VariableScope) error {
	paints, err := b.jamPaints(ctx, n.ID, slot, false, scope)
	if err != nil {
		return err
	}
	source, _ := slot.Authored["textData"].(map[string]any)
	derived, _ := slot.Derived["derivedTextData"].(map[string]any)
	if codec.LiveList(source, derived) {
		return b.drawLiveList(ctx, n, transform, source, derived, paints, nil, scope)
	}
	if codec.HasTextRuns(source) {
		return b.drawTextRuns(ctx, n, transform, source, derived, paints, nil, scope, false)
	}
	glyphs, rects, err := b.doc.DecodePlacedStyledTextDrawing(ctx, n.Text, source, derived)
	if err != nil {
		return err
	}
	if len(glyphs) != 0 {
		var decorations []codec.Bounds
		for _, r := range rects {
			if r.StyleID != 0 {
				return fmt.Errorf("FigJam label decoration lacks a text style")
			}
			decorations = append(decorations, r.Bounds)
		}
		return b.drawTextOutlines(ctx, n, transform, glyphs, decorations, paints)
	}
	if err := n.ArchivedFontLayoutError(); err != nil && n.NamedOpticalFace() == "" {
		return err
	}
	draw := TextDraw(n)
	draw.Transform = transform
	if b.layout.renderer == nil {
		return fmt.Errorf("FigJam label needs a native renderer")
	}
	if _, _, ok := b.layout.renderer.MeasureTextBox(ctx, draw, max(n.Width, 1)); !ok {
		return fmt.Errorf("cannot shape FigJam label %s in %s", n.ID, n.FontFamily)
	}
	for _, p := range paints {
		if !visiblePaint(p) {
			continue
		}
		p.Opacity *= n.Opacity
		if err := b.setTextPaint(ctx, n.ID, &draw, p); err != nil {
			return err
		}
		b.frame.Draws = append(b.frame.Draws, draw)
	}
	return b.checkDrawLimit(0)
}
