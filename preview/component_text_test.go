package preview

import (
	"bytes"
	"math"
	"reflect"
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func TestPlacedTypographyRealFIG(t *testing.T) {
	for _, sample := range []struct {
		fixture, path, fontStyle       string
		weight, glyphs, draws          int
		lineHeight, spacing, baselineX float32
	}{
		{"gold-preview", "1:3491/1:1080/1:1074", "Medium", 500, 27, 31, 24, 0, 0},
		{"gold-preview", "1:3492/1:1080/1:1074", "Medium", 500, 23, 27, 24, 0, 0},
		{"gold-preview", "1:3493/1:1080/1:1074", "Medium", 500, 24, 28, 24, 0, 0},
		{"gold-preview", "1:3501/1:1527/1:1500/1:1167/1:1111", "Semi Bold", 600, 6, 79, 24, 24, .19843674},
		{"gold-preview", "1:3517/1:3398/1:3366", "Semi Bold", 600, 7, 36, 24, 24, .025625229},
		{"material3", "55595:3790/52040:21484", "Regular", 400, 35, 60, 24, 0, 0},
	} {
		rootID, _, _ := strings.Cut(sample.path, "/")
		t.Run(rootID, func(t *testing.T) {
			ctx := t.Context()
			doc := openEffectFixture(t, sample.fixture)
			root, err := figcodec.ParseID(rootID)
			if err != nil {
				t.Fatal(err)
			}
			view := effectViewport(t, doc, root)
			frame, err := Frame(ctx, doc, root, view)
			if err != nil || len(frame.Draws) != sample.draws {
				t.Fatalf("原稿放置的绘制数 = %d，期望 %d: %v", len(frame.Draws), sample.draws, err)
			}
			rootNode, _ := doc.Node(root)
			parent, _, err := NewLayoutView(doc, nil).WorldTransform(ctx, rootNode.Parent)
			if err != nil {
				t.Fatal(err)
			}
			xScale := float32(view.Width) / view.Bounds.Width
			yScale := float32(view.Height) / view.Bounds.Height
			transform := multiply([6]float32{xScale, 0, -view.Bounds.X * xScale, 0, yScale, -view.Bounds.Y * yScale}, parent)
			var matched, hiddenLink bool
			err = doc.WalkInstance(ctx, root, func(o figcodec.InstanceOccurrence, children func() error) error {
				previous := transform
				transform = multiply(transform, o.Layer.Transform)
				defer func() { transform = previous }()
				if o.Path == "55595:3790/52040:21483" {
					hiddenLink = true
					checkPlacedMaterialLink(t, doc, o)
				}
				if o.Path != sample.path {
					return children()
				}
				matched = true
				node, metrics, units := o.Layer, map[string]any(nil), float32(0)
				for _, edit := range o.Edits {
					if text, ok := edit.TextData["characters"].(string); ok {
						node.Text = text
					}
					var err error
					node, err = applyOccurrenceTypography(node, edit)
					if err != nil {
						return err
					}
					if edit.TextMetrics != nil {
						metrics, units = edit.TextMetrics, edit.PlacementUnits()
					}
				}
				family := "Inter"
				if sample.fixture == "material3" {
					family = "Roboto"
					ranges := figcodec.TextStyleRanges(node.Text, o.PropertyTextData)
					if len(ranges) != 2 || ranges[0] != (figcodec.TextStyleRange{Start: 0, End: 1, StyleID: 6}) ||
						ranges[1] != (figcodec.TextStyleRange{Start: 1, End: 35, StyleID: 7}) {
						t.Fatalf("真实组件属性的 UTF-16 区间错误: %v", ranges)
					}
				}
				weight, italic := figcodec.RecordedFontFace(node.FontFamily, node.FontStyle, metrics)
				if node.FontFamily != family || node.FontStyle != sample.fontStyle || italic || weight != sample.weight ||
					node.ParagraphSpacing != sample.spacing || node.LineHeight.Pixels(node.FontSize) != sample.lineHeight {
					t.Fatalf("原稿排版字段不符: %s %s，字重 %d，段距 %g，行高 %g",
						node.FontFamily, node.FontStyle, weight, node.ParagraphSpacing, node.LineHeight.Value)
				}
				glyphs, decorations, err := doc.DecodePlacedTextDrawing(ctx, node.Text, metrics)
				if err != nil || len(glyphs) != sample.glyphs || len(decorations) != 0 || glyphs[0].X != sample.baselineX {
					t.Fatalf("原稿放置的字形或装饰不符: %d / %d / %v", len(glyphs), len(decorations), err)
				}
				placed := multiply(transform, [6]float32{units, 0, 0, 0, units, 0})
				next, count := 0, 0
				for _, glyph := range glyphs {
					if len(glyph.Commands) == 0 {
						continue
					}
					y := float32(math.Floor(float64(glyph.Y) + .5))
					want := multiply(placed, [6]float32{glyph.FontSize, 0, glyph.X, 0, -glyph.FontSize, y})
					for next < len(frame.Draws) {
						draw := frame.Draws[next]
						next++
						if draw.Op == figrender.Path && draw.Transform == want && bytes.Equal(draw.Encoded, glyph.Commands) {
							count++
							break
						}
					}
				}
				if count != len(glyphs) {
					t.Fatalf("原始字形路径或位置未进入 Go 绘制: %d / %d", count, len(glyphs))
				}
				t.Logf("%s: %d 条绘制，%d 个可见字形，%s %s %d", root, len(frame.Draws), count, family, node.FontStyle, weight)
				return children()
			})
			if err != nil || !matched || sample.fixture == "material3" && !hiddenLink {
				t.Fatalf("无法验证文字出现项 %s: %v", sample.path, err)
			}
		})
	}
}

func checkPlacedMaterialLink(t *testing.T, doc *figcodec.Document, o figcodec.InstanceOccurrence) {
	t.Helper()
	if o.Layer.Visible || len(o.Edits) != 2 || o.Edits[0].Hyperlink == nil || len(o.Edits[0].Hyperlink) != 0 ||
		o.Edits[0].Typography["textDecoration"] != "NONE" || o.Layer.TextFormat.Decoration != "UNDERLINE" {
		t.Fatal("Material 原稿应清除隐藏放置的链接和装饰")
	}
	source, metrics, err := doc.TextData(t.Context(), o.Layer.ID)
	if err != nil {
		t.Fatal(err)
	}
	placed := o.Edits[1].TextMetrics
	sourceRects, err := figcodec.StyledTextDecorationRects(metrics)
	if err != nil || len(sourceRects) != 1 || sourceRects[0].Y != 26.34375 || sourceRects[0].Height != 1.171875 ||
		placed["decorations"] != nil || placed["hyperlinkBoxes"] != nil || !reflect.DeepEqual(placed["glyphs"], metrics["glyphs"]) {
		t.Fatalf("Material 的源和放置字形或下划线不符: %v", err)
	}
	// 对原稿隐藏图层单独验证文字绘制，整实例仍按原稿可见性生成帧。
	styles := figcodec.NewStyleResolver(doc)
	b := frameBuilder{doc: doc, styles: styles}
	ink := defaultTextFills(nil)
	handled, err := b.drawOccurrenceText(t.Context(), o.Layer, [6]float32{1, 0, 0, 0, 1, 0}, source, ink, o, nil, false)
	if err != nil || !handled || len(b.frame.Draws) != 20 {
		t.Fatalf("清除链接和下划线后的原稿放置应绘制 20 个字形: %d / %v", len(b.frame.Draws), err)
	}
	for _, draw := range b.frame.Draws {
		if draw.Op != figrender.Path {
			t.Fatal("继承了已清除的下划线，或未使用保存字形")
		}
	}
	// 重新使用原装饰，链接目标继续独立于装饰绘制。
	o.Edits[0].Hyperlink = map[string]any{"url": "https://example.invalid/"}
	o.Edits[0].Typography = map[string]any{"textDecoration": "UNDERLINE"}
	o.Edits[1].TextMetrics = metrics
	b.frame.Draws = nil
	handled, err = b.drawOccurrenceText(t.Context(), o.Layer, [6]float32{1, 0, 0, 0, 1, 0}, source, ink, o, nil, false)
	if err != nil || !handled || len(b.frame.Draws) != 21 {
		t.Fatalf("带显式下划线时应同时绘制字形和装饰: %d / %v", len(b.frame.Draws), err)
	}
	last := b.frame.Draws[20]
	if last.Op != figrender.Rectangle || last.Transform[2] != sourceRects[0].X ||
		last.Transform[5] != sourceRects[0].Y || last.Width != sourceRects[0].Width || last.Height != sourceRects[0].Height {
		t.Fatal("链接的显式下划线没有使用源装饰位置")
	}
}

func TestPlacedTextRejectsStaleFontAndUsesSavedLineOffsets(t *testing.T) {
	doc := openEffectFixture(t, "gold-preview")
	ctx := t.Context()
	id, _ := figcodec.ParseID("1:1074")
	node, _ := doc.Node(id)
	node.ParagraphIndent, node.ParagraphSpacing = 7, 12
	source, original, err := doc.TextData(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	// 从原稿取两个真实轮廓，在最小的两段记录中分别保存其位置。
	path := original["glyphs"].([]any)[0].(map[string]any)["commandsBlob"]
	point := func(x, y float32) map[string]any { return map[string]any{"x": x, "y": y} }
	baseline := func(first, end uint32, x, y float32) map[string]any {
		return map[string]any{"firstCharacter": first, "endCharacter": end, "lineHeight": float32(24), "position": point(x, y)}
	}
	glyph := func(first uint32, x, y float32) map[string]any {
		return map[string]any{"commandsBlob": path, "firstCharacter": first, "fontSize": float32(16), "position": point(x, y)}
	}
	font := map[string]any{"family": "Inter", "style": "Medium", "postscript": "Inter-Medium"}
	metrics := map[string]any{
		"fontMetaData": original["fontMetaData"],
		"baselines":    []any{baseline(0, 2, 7, 18), baseline(2, 3, 7, 54)},
		"glyphs":       []any{glyph(0, 7, 18), glyph(2, 8.5, 53.5)},
	}
	typography := map[string]any{"fontName": font}
	root, _ := figcodec.ParseID("1:3491")
	var placed figcodec.InstanceOccurrence
	err = doc.WalkInstance(ctx, root, func(o figcodec.InstanceOccurrence, children func() error) error {
		if o.Path == "1:3491/1:1080/1:1074" {
			placed = o
		}
		return children()
	})
	if err != nil || len(placed.Edits) != 2 {
		t.Fatalf("原稿放置缺少覆盖和派生记录: %v", err)
	}
	placed.Edits[0].Typography = typography
	hint := map[string]any{"lineType": "PLAIN", "isFirstLineOfList": true, "indentationLevel": int32(0)}
	placed.Edits[0].TextData = map[string]any{
		"characters": "A\nB",
		"lines":      []any{hint, map[string]any{"lineType": "PLAIN"}},
	}
	placed.Edits[1].TextMetrics = metrics
	draw := func(changed bool) ([]figrender.Draw, error) {
		b := frameBuilder{doc: doc, styles: figcodec.NewStyleResolver(doc)}
		_, err := b.drawOccurrenceText(ctx, node, [6]float32{1, 0, 0, 0, 1, 0}, source, defaultTextFills(nil), placed, nil, changed)
		return b.frame.Draws, err
	}
	draws, err := draw(false)
	if err != nil || len(draws) != 2 || draws[0].Transform[2] != 7 || draws[0].Transform[5] != 18 ||
		draws[1].Transform[2] != 8.5 || draws[1].Transform[5] != 54 {
		t.Fatalf("保存的段落缩进和行内字形坐标未保留: %d / %v", len(draws), err)
	}
	if hint["isFirstLineOfList"] != true {
		t.Fatal("缓存绘制改写了原稿段落字段")
	}
	for _, field := range []string{"indentationLevel", "styleId", "unknown"} {
		original, present := hint[field]
		hint[field] = int32(1)
		if draws, err := draw(false); err == nil || !strings.Contains(err.Error(), field) || len(draws) != 0 {
			t.Fatalf("段落字段 %s 没有得到验证: %v", field, err)
		}
		if present {
			hint[field] = original
		} else {
			delete(hint, field)
		}
	}
	placed.Edits[1].TextMetrics = nil
	if draws, err := draw(false); err == nil || !strings.Contains(err.Error(), "derivedTextData") || len(draws) != 0 {
		t.Fatalf("无缓存的段落覆盖进入绘制: %v", err)
	}
	placed.Edits[1].TextMetrics = metrics
	lastLine := metrics["baselines"].([]any)[1].(map[string]any)
	lastLine["endCharacter"] = uint32(2)
	if draws, err := draw(false); err == nil || !strings.Contains(err.Error(), "baselines") || len(draws) != 0 {
		t.Fatalf("段落覆盖使用了未覆盖当前字符的缓存: %v", err)
	}
	lastLine["endCharacter"] = uint32(3)
	if draws, err := draw(true); err == nil || len(draws) != 0 {
		t.Fatal("活动绑定改变排版后仍使用旧字形")
	}
	typography["fontName"] = map[string]any{"family": "Inter", "style": "Bold Italic"}
	if draws, err := draw(false); err == nil || !strings.Contains(err.Error(), "fontMetaData") || len(draws) != 0 {
		t.Fatalf("修改字体后错误借用了原字体轮廓: %v", err)
	}
	typography["fontName"] = font
	placed.Edits = append(placed.Edits, figcodec.InstanceEdit{TextData: map[string]any{"characters": "C\nD"}})
	if draws, err := draw(false); err == nil || !strings.Contains(err.Error(), "derivedTextData") || len(draws) != 0 {
		t.Fatalf("更外层同长字符覆盖仍绘制了原来的字形: %v", err)
	}
}

func TestMaterialTitlePlacementReadsTextAlignment(t *testing.T) {
	ctx := t.Context()
	doc := openEffectFixture(t, "material3")
	owner := figcodec.ID{Session: 52040, Local: 21669}
	layer := figcodec.ID{Session: 52040, Local: 21482}
	g, err := doc.InstanceGeometry(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	g, err = doc.ResolveInstanceEdits(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	edit := g.Overrides[layer.String()]
	if edit.Typography["textAlignHorizontal"] != "LEFT" {
		t.Fatalf("Badges 源标题不再声明左对齐：%+v", edit.Typography)
	}
	node, _ := doc.Node(layer)
	node.TextFormat.Horizontal = "RIGHT"
	n, err := applyOccurrenceTypography(node, edit)
	if err != nil || n.TextFormat.Horizontal != "LEFT" {
		t.Fatalf("未采用源放置对齐：%+v / %v", n.TextFormat, err)
	}
	edit.Typography = map[string]any{"textAlignVertical": "BOTTOM", "textAlignHorizontal": "CENTER"}
	n, err = applyOccurrenceTypography(n, edit)
	if err != nil || n.TextFormat.Horizontal != "CENTER" || n.TextFormat.Vertical != "BOTTOM" {
		t.Fatalf("放置对齐：%+v / %v", n.TextFormat, err)
	}
	edit.Typography["textAlignHorizontal"] = "UNKNOWN"
	if _, err := applyOccurrenceTypography(n, edit); err == nil {
		t.Fatal("不可识别的对齐不应进入原生绘制")
	}
}

func TestPlacedMaxLinesChecksArchivedBoundsAndCut(t *testing.T) {
	point := func(x, y float32) map[string]any { return map[string]any{"x": x, "y": y} }
	row := func(top, baseline float32) map[string]any {
		return map[string]any{"lineY": top, "position": point(0, baseline)}
	}
	glyph := func(y float32) map[string]any { return map[string]any{"position": point(0, y)} }
	node := figcodec.Node{Kind: "TEXT", Width: 204, Height: 72,
		TextFormat: figcodec.TextFormat{AutoResize: "HEIGHT", MaxLines: 3, Truncate: true}}
	cache := func(width float32, cut int32, truncated float32) map[string]any {
		return map[string]any{"layoutSize": point(width, 96), "truncatedHeight": truncated, "truncationStartIndex": cut,
			"baselines": []any{row(0, 17), row(24, 41), row(48, 65), row(72, 89)},
			"glyphs":    []any{glyph(17), glyph(41), glyph(65), glyph(89)}}
	}
	if err := checkPlacedLineLimit(node, cache(204, 3, 72), 1); err != nil {
		t.Fatal(err)
	}
	for name, invalid := range map[string]map[string]any{
		"无同路径缓存":    nil,
		"不同的布局宽度":   cache(344, 3, 72),
		"更早的截断字形":   cache(204, 2, 72),
		"保存高度与放置不同": cache(204, 3, 48),
		"超过上限仍未截断":  cache(204, -1, -1),
	} {
		t.Run(name, func(t *testing.T) {
			if err := checkPlacedLineLimit(node, invalid, 1); err == nil || !strings.Contains(err.Error(), "maxLines") {
				t.Fatalf("误收不一致的放置缓存: %v", err)
			}
		})
	}
	node.TextFormat.MaxLines = 0
	node.TextFormat.Truncate = false
	node.Height = 96
	if err := checkPlacedLineLimit(node, cache(204, -1, -1), 1); err != nil {
		t.Fatalf("完整字形应支持明确清除行数上限: %v", err)
	}
	if err := checkPlacedLineLimit(node, cache(204, 3, 72), 1); err == nil {
		t.Fatal("清除行数上限后沿用了截断缓存")
	}
	for _, bad := range []any{float32(3), int32(-1), nil, "3"} {
		edit := figcodec.InstanceEdit{Presentation: map[string]any{"maxLines": bad}}
		if err := checkInstanceEdit(node, edit); err == nil {
			t.Fatalf("接受了无效行数声明 %v", bad)
		}
	}
}
