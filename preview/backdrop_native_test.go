//go:build gofig_native && cgo

package preview

import (
	"bytes"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/prepare"
)

func TestNativeBackdropBlurPlacedPixels(t *testing.T) {
	ctx := t.Context()
	renderer := nativeEffectRenderer(t)
	viewport := Viewport{Bounds: figcodec.Bounds{Width: 64, Height: 48}, Width: 64, Height: 48}
	ids := []figcodec.ID{{Local: 2}, {Local: 3}}
	instance := figcodec.ID{Local: 200}
	paint := func(r, g, b, opacity float32) []any {
		p := occurrenceTestPaint(r, g, b, 1)
		p[0].(map[string]any)["opacity"] = opacity
		return p
	}
	create := func(visible, solid, rotated bool) *figcodec.Document {
		layers := []any{
			occurrenceTestLayer(2, 1, "RECTANGLE", 0, 0, 64, 48, map[string]any{"fillPaints": paint(32.0/255, 64.0/255, 96.0/255, 1)}),
			occurrenceTestLayer(3, 1, "FRAME", 8, 4, 44, 36, map[string]any{"frameMaskDisabled": false}),
			occurrenceTestLayer(4, 1, "SYMBOL", 0, 0, 48, 28, map[string]any{
				"frameMaskDisabled": true, "cornerRadius": float32(6), "fillPaints": paint(1, 1, 1, .75),
				"effects": []any{map[string]any{"type": "BACKGROUND_BLUR", "radius": float32(4), "visible": visible}},
			}),
			occurrenceTestLayer(5, 4, "RECTANGLE", 12, 10, 7, 5, map[string]any{"fillPaints": paint(1, 0, 0, .5)}),
		}
		for y := range 9 {
			for x := range 11 {
				level := float32((x + y) % 2)
				if solid {
					level = 48.0 / 255
				}
				layers = append(layers, occurrenceTestLayer(uint32(10+y*11+x), 3, "RECTANGLE", float32(x*4), float32(y*4), 4, 4,
					map[string]any{"fillPaints": paint(level, level, level, 1)}))
			}
		}
		placed := map[string]any{"symbolData": occurrenceTestSymbol(4)}
		if rotated {
			placed["transform"] = map[string]any{"m00": float32(0), "m01": float32(-1), "m02": float32(32),
				"m10": float32(1), "m11": float32(0), "m12": float32(4)}
		}
		layers = append(layers, occurrenceTestLayer(200, 3, "INSTANCE", 4, 2, 48, 28, placed),
			occurrenceTestLayer(201, 3, "RECTANGLE", 25, 16, 19, 8, map[string]any{"fillPaints": paint(0, 1, 0, .5)}))
		return occurrenceTestDocument(t, nil, layers...)
	}
	pixels := func(doc *figcodec.Document, want ...effectPixel) []byte {
		t.Helper()
		frame, err := NewLayoutView(doc, renderer).SelectionFrame(ctx, ids, viewport)
		if err != nil {
			t.Fatal(err)
		}
		return compareEffectPixels(t, renderer, frame, want, 2)
	}
	doc := create(true, false, false)
	view := NewLayoutView(doc, renderer)
	if err := view.CheckInstanceDrawing(ctx, instance); err != nil {
		t.Fatal(err)
	}
	if err := prepare.CheckCompatibilityWithDrawing(ctx, doc, view.CheckInstanceDrawing, instance); err != nil {
		t.Fatal(err)
	}
	// 与 TS CanvasKit 半径 4 对照。采样包含圆角外、父裁剪外、子项及后画的同级内容。
	pixels(doc, effectPixel{12, 6, 255, 255, 255}, effectPixel{17, 12, 220, 220, 220}, effectPixel{20, 12, 225, 225, 225},
		effectPixel{30, 17, 236, 108, 108}, effectPixel{31, 17, 220, 220, 220}, effectPixel{32, 22, 220, 220, 220},
		effectPixel{33, 22, 108, 236, 108}, effectPixel{52, 17, 32, 64, 96})
	pixels(create(false, false, false), effectPixel{17, 12, 191, 191, 191}, effectPixel{20, 12, 255, 255, 255},
		effectPixel{30, 17, 223, 96, 96}, effectPixel{33, 22, 96, 223, 96})
	for _, visible := range []bool{true, false} {
		pixels(create(visible, true, false), effectPixel{17, 12, 203, 203, 203}, effectPixel{20, 12, 203, 203, 203},
			effectPixel{30, 17, 229, 102, 102}, effectPixel{33, 22, 102, 229, 102})
	}
	pixels(create(true, false, true), effectPixel{17, 12, 220, 220, 220}, effectPixel{43, 22, 0, 128, 0}, effectPixel{48, 12, 0, 0, 0})
	if err := doc.SetGeometry(ctx, instance, figcodec.GeometryChange{X: new(float32(12))}); err != nil {
		t.Fatal(err)
	}
	pixels(doc, effectPixel{17, 12, 0, 0, 0}, effectPixel{24, 12, 222, 222, 222}, effectPixel{30, 17, 216, 216, 216})
	if err := doc.SetGeometry(ctx, instance, figcodec.GeometryChange{Opacity: new(float32(.5))}); err != nil {
		t.Fatal(err)
	}
	// 实例的新合成层不含外层棋盘。外层仍透过半透明白色可见。
	edited := pixels(doc, effectPixel{24, 12, 96, 96, 96}, effectPixel{33, 22, 48, 176, 48})
	if !bytes.Equal(edited, pixels(reopenEffectFixture(t, doc))) {
		t.Fatal("背景模糊的位移或透明度未通过保存重开")
	}
}

func TestNativeBackdropBlurUsesArchivedEllipse(t *testing.T) {
	doc := occurrenceTestDocument(t, nil, occurrenceTestLayer(2, 1, "ELLIPSE", 0, 0, 10, 10,
		map[string]any{"effects": []any{map[string]any{"type": "BACKGROUND_BLUR", "radius": float32(4)}}}))
	id := figcodec.ID{Local: 2}
	viewport := Viewport{Bounds: figcodec.Bounds{Width: 10, Height: 10}, Width: 10, Height: 10}
	frame, err := Frame(t.Context(), doc, id, viewport)
	if err != nil {
		t.Fatal(err)
	}
	if len(frame.Draws) == 0 || !frame.Draws[0].ClipOval || frame.Draws[0].Effect == nil {
		t.Fatalf("missing oval backdrop: %v", frame.Draws)
	}
	if err := prepare.CheckCompatibilityFor(t.Context(), doc, id); err != nil {
		t.Fatal(err)
	}
}
