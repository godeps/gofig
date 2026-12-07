//go:build gofig_native && cgo

package preview

import (
	"github.com/godeps/gofig/internal/testfixture"

	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func TestNativeImageAndEditableText(t *testing.T) {
	ctx := context.Background()
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以验证原生文字绘制")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	doc, err := figcodec.NewDocument(ctx, "海报")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	red := color.RGBA{R: 185, G: 35, B: 48, A: 255}
	bitmap := image.NewRGBA(image.Rect(0, 0, 8, 12))
	draw.Draw(bitmap, bitmap.Bounds(), image.NewUniform(red), image.Point{}, draw.Src)
	var source bytes.Buffer
	if err := png.Encode(&source, bitmap); err != nil {
		t.Fatal(err)
	}
	canvas := figcodec.Bounds{Width: 320, Height: 180}
	background, err := doc.AddLayer(ctx, figcodec.LayerSpec{
		Parent: page, Kind: "RECTANGLE", Name: "图片", Bounds: canvas, Image: source.Bytes(),
	})
	if err != nil {
		t.Fatal(err)
	}
	title, err := doc.AddLayer(ctx, figcodec.LayerSpec{
		Parent: page, Kind: "TEXT", Name: "标题", Text: "Peek FIG",
		Bounds: figcodec.Bounds{X: 24, Y: 20, Width: 260, Height: 64},
		Solid:  &figcodec.Color{R: 1, G: 1, B: 1, A: 1}, FontFamily: "DejaVu Sans", FontStyle: "Regular", FontSize: 36,
	})
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := doc.Write(ctx, &output); err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(bytes.NewReader(output.Bytes()), int64(output.Len()))
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := figcodec.OpenDocument(ctx, archive)
	if err != nil {
		t.Fatal(err)
	}
	restoredPage, _ := reopened.Node(page)
	restoredTitle, found := reopened.Node(title)
	if !found || restoredTitle.Text != "Peek FIG" || !reflect.DeepEqual(restoredPage.Children, []figcodec.ID{background, title}) {
		t.Fatalf("重开的 FIG 图层或文字不符: %+v / %+v", restoredPage.Children, restoredTitle)
	}
	if err := reopened.SetText(ctx, title, "Peek Go FIG"); err != nil {
		t.Fatal(err)
	}
	frame, err := Frame(ctx, reopened, page, Viewport{Bounds: canvas, Width: 320, Height: 180})
	if err != nil {
		t.Fatal(err)
	}
	preview, err := renderer.PNG(ctx, frame)
	if err != nil {
		t.Fatal(err)
	}
	raster, err := png.Decode(bytes.NewReader(preview))
	if err != nil {
		t.Fatal(err)
	}
	if raster.Bounds() != image.Rect(0, 0, 320, 180) || color.RGBAModel.Convert(raster.At(2, 2)) != red {
		t.Fatalf("PNG 尺寸或背景像素不符: %v / %v", raster.Bounds(), raster.At(2, 2))
	}
	whitePixels := 0
	for y := 20; y < 90; y++ {
		for x := 24; x < 284; x++ {
			if color.RGBAModel.Convert(raster.At(x, y)) == (color.RGBA{R: 255, G: 255, B: 255, A: 255}) {
				whitePixels++
			}
		}
	}
	if whitePixels < 100 {
		t.Fatalf("PNG 上的文字覆盖面积过小: %d", whitePixels)
	}
}

func TestMaterial3SavedTextOutlinesRemainEditable(t *testing.T) {
	ctx := t.Context()
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以验证原生文字绘制")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	file, err := os.Open(testfixture.Require(t, filepath.Join("..", "testdata", "fixtures", "material3.fig")))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(file, info.Size())
	if err != nil {
		t.Fatal(err)
	}
	doc, err := figcodec.OpenDocument(ctx, archive)
	if err != nil {
		t.Fatal(err)
	}
	id := figcodec.ID{Session: 49805, Local: 38905}
	layer, found := doc.Node(id)
	if !found || layer.FontFamily != "Roboto" || layer.FontSize != 64 {
		t.Fatal("Material 3 的已保存字形样例不存在")
	}
	viewport := Viewport{Bounds: figcodec.Bounds{Width: 78, Height: 76}, Width: 78, Height: 76}
	frame, err := Frame(ctx, doc, id, viewport)
	if err != nil || len(frame.Draws) != 2 || frame.Draws[0].Op != figrender.Path || frame.Draws[1].Op != figrender.Path {
		t.Fatalf("原稿文字未按保存的两个字形绘制: %d, %v", len(frame.Draws), err)
	}
	data, err := renderer.PNG(ctx, frame)
	if err != nil {
		t.Fatal(err)
	}
	raster, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var ink int
	for y := 0; y < 76; y++ {
		for x := 0; x < 78; x++ {
			r, g, b, _ := raster.At(x, y).RGBA()
			if r < 0xff00 || g < 0xff00 || b < 0xff00 {
				ink++
			}
		}
	}
	if ink < 100 {
		t.Fatalf("保存轮廓的可见像素不足: %d", ink)
	}
	if err := doc.SetText(ctx, id, "Go"); err != nil {
		t.Fatal(err)
	}
	edited, err := Frame(ctx, doc, id, viewport)
	if err != nil || len(edited.Draws) != 1 || edited.Draws[0].Op != figrender.Text ||
		edited.Draws[0].Characters != "Go" {
		t.Fatalf("文字编辑没有令旧字形失效: %d, %v", len(edited.Draws), err)
	}
}

func TestNativeGrayscaleLeavesOriginalImageAndOpacityIntact(t *testing.T) {
	ctx := t.Context()
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以初始化 Skia 渲染器")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	source := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	source.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 255})
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, source); err != nil {
		t.Fatal(err)
	}
	mono := figrender.Draw{
		Op: figrender.Image, Transform: [6]float32{1, 0, 0, 0, 1, 0}, Width: 4, Height: 4,
		ARGB: 0xff000000, Encoded: encoded.Bytes(), ImageGrayscale: true,
	}
	plain := mono
	plain.ImageGrayscale, plain.Transform[2] = false, 4
	data, err := renderer.PNG(ctx, figrender.Frame{Width: 8, Height: 4, Draws: []figrender.Draw{mono, plain}})
	if err != nil {
		t.Fatal(err)
	}
	result, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if color.RGBAModel.Convert(result.At(2, 2)) != (color.RGBA{R: 54, G: 54, B: 54, A: 255}) ||
		color.RGBAModel.Convert(result.At(6, 2)) != (color.RGBA{R: 255, A: 255}) {
		t.Fatalf("原生图片调色前后的像素不符: %v / %v", result.At(2, 2), result.At(6, 2))
	}
}

func TestNativeFlexPositions(t *testing.T) {
	got, err := figrender.CalculateFlex(context.Background(), figrender.FlexFrame{
		Direction: figrender.Row, Width: 180, Height: 80, Gap: 10, Padding: [4]float32{8, 12, 8, 12},
	}, []figrender.FlexItem{{Width: 30, Height: 20}, {Width: 40, Height: 24, Grow: 1}})
	if err != nil {
		t.Fatal(err)
	}
	want := []figrender.Layout{{X: 12, Y: 8, Width: 30, Height: 20}, {X: 52, Y: 8, Width: 116, Height: 24}}
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("自动布局不符: 预期 %+v，实际 %+v", want, got)
	}
}

func TestNativeTextUsesExplicitLineHeightAndTracking(t *testing.T) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以加载原生画布")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	draw := figrender.Draw{
		Op: figrender.Text, Width: 300, Height: 100, Characters: "Design", FontFamily: "DejaVu Sans", FontSize: 20,
	}
	width, height, ok := renderer.MeasureText(t.Context(), draw)
	if !ok {
		t.Fatal("原生默认排版测量失败")
	}
	draw.LineHeight, draw.LetterSpacing = 42, 4
	spacedWidth, spacedHeight, ok := renderer.MeasureText(t.Context(), draw)
	if !ok || spacedWidth <= width+10 || spacedHeight < 41 || spacedHeight > 43 || spacedHeight <= height {
		t.Fatalf("原生排版未应用字距或行高: 默认 %.2f×%.2f，调整后 %.2f×%.2f", width, height, spacedWidth, spacedHeight)
	}
}

func TestNativeEllipseArcKeepsCutout(t *testing.T) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以加载原生画布")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	for _, test := range []struct {
		name string
		arc  figrender.EllipseArc
		hit  image.Point
		miss image.Point
	}{
		{
			name: "扇形环", arc: figrender.EllipseArc{End: math.Pi / 2, Inner: 0.5},
			hit: image.Pt(65, 50), miss: image.Pt(65, 30),
		},
		{
			name: "整环", arc: figrender.EllipseArc{Start: 0.23, End: 0.23 + 2*math.Pi, Inner: 0.5},
			hit: image.Pt(65, 30), miss: image.Pt(78, 4),
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			output, err := renderer.PNG(t.Context(), figrender.Frame{
				Width: 80, Height: 80, BackgroundARGB: 0xffffffff,
				Draws: []figrender.Draw{{Op: figrender.Ellipse, Transform: [6]float32{1, 0, 0, 0, 1, 0},
					Width: 80, Height: 80, ARGB: 0xffff0000, Arc: &test.arc}},
			})
			if err != nil {
				t.Fatal(err)
			}
			raster, err := png.Decode(bytes.NewReader(output))
			if err != nil {
				t.Fatal(err)
			}
			rgb := func(point image.Point) color.RGBA {
				return color.RGBAModel.Convert(raster.At(point.X, point.Y)).(color.RGBA)
			}
			if rgb(test.hit).G > 20 || rgb(test.miss).G < 240 || rgb(image.Pt(40, 40)).G < 240 {
				t.Fatal("椭圆弧区域或镂空渲染错误")
			}
		})
	}
}

func TestNativeFontFeatureDisablesLigatures(t *testing.T) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以加载原生画布")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	draw := TextDraw(figcodec.Node{
		Text: "office office office office", Width: 800, Height: 60,
		FontFamily: "DejaVu Sans", FontSize: 36,
		FontFeatures: []figcodec.FontFeature{{Tag: "LIGA", Enabled: true}},
	})
	withLigatures, _, first := renderer.MeasureText(t.Context(), draw)
	draw.FontFeatures[0].Enabled = false
	withoutLigatures, _, second := renderer.MeasureText(t.Context(), draw)
	if !first || !second || math.Abs(float64(withLigatures-withoutLigatures)) < 0.25 {
		t.Fatalf("关闭连字后原生字宽未变化: %.2f / %.2f", withLigatures, withoutLigatures)
	}
}

func TestNativeParagraphSpacingAndIndentAgreeWithTextMeasurement(t *testing.T) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以验证段落排版")
	}
	ctx := t.Context()
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	draw := TextDraw(figcodec.Node{Text: "A\nA", Width: 160, Height: 110, FontFamily: "DejaVu Sans", FontSize: 20,
		Transform: [6]float32{1, 0, 0, 0, 1, 0}, ParagraphSpacing: 1})
	draw.ARGB = 0xff000000
	width, height, ok := renderer.MeasureTextBox(ctx, draw, draw.Width)
	draw.ParagraphIndent, draw.ParagraphSpacing = 16, 33
	measuredWidth, measuredHeight, spaced := renderer.MeasureTextBox(ctx, draw, draw.Width)
	if !ok || !spaced || math.Abs(float64(measuredWidth-width-16)) > .5 || math.Abs(float64(measuredHeight-height-32)) > .5 {
		t.Fatalf("段落间距或首行缩进未计入尺寸: %f x %f -> %f x %f", width, height, measuredWidth, measuredHeight)
	}
	raster, err := renderer.PNG(ctx, figrender.Frame{Width: 160, Height: 110, BackgroundARGB: 0xffffffff, Draws: []figrender.Draw{draw}})
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(raster))
	if err != nil {
		t.Fatal(err)
	}
	var rows []int
	for y := 0; y < 110; y++ {
		for x := 16; x < 45; x++ {
			r, _, _, _ := img.At(x, y).RGBA()
			if r < 0x6000 {
				rows = append(rows, y)
				break
			}
		}
	}
	if len(rows) == 0 || rows[len(rows)-1]-rows[0] < 48 {
		t.Fatalf("PNG 未绘制按间距放置的两个段落: %v", rows)
	}
}

func TestNativeFlexWrapUsesSeparateGaps(t *testing.T) {
	container, got, err := figrender.MeasureFlex(t.Context(), figrender.FlexFrame{
		Direction: figrender.Row, Width: 60, HugHeight: true, Wrap: true, Gap: 3, CrossGap: 7,
	}, []figrender.FlexItem{{Width: 38, Height: 12}, {Width: 38, Height: 16}})
	if err != nil {
		t.Fatal(err)
	}
	want := []figrender.Layout{{X: 0, Y: 0, Width: 38, Height: 12}, {X: 0, Y: 19, Width: 38, Height: 16}}
	if container.Width != 60 || container.Height != 35 || !reflect.DeepEqual(want, got) {
		t.Fatalf("自动换行尺寸不符: 容器 %+v，子项 %+v", container, got)
	}
}

func TestNativeGradientUsesLayerCoordinates(t *testing.T) {
	ctx := t.Context()
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以加载原生画布")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	doc, err := figcodec.NewDocument(ctx, "Gradients")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	bounds := figcodec.Bounds{Width: 150, Height: 90}
	layer, err := doc.AddLayer(ctx, figcodec.LayerSpec{Parent: page, Kind: "RECTANGLE", Bounds: bounds})
	if err != nil {
		t.Fatal(err)
	}
	err = doc.SetLinearFill(ctx, layer, figcodec.Color{R: 1, A: 1}, figcodec.Color{B: 1, A: 1}, "bottom-top")
	if err != nil {
		t.Fatal(err)
	}
	frame, err := Frame(ctx, doc, page, Viewport{Bounds: bounds, Width: 150, Height: 90})
	if err != nil {
		t.Fatal(err)
	}
	output, err := renderer.PNG(ctx, frame)
	if err != nil {
		t.Fatal(err)
	}
	raster, err := png.Decode(bytes.NewReader(output))
	if err != nil {
		t.Fatal(err)
	}
	top := color.RGBAModel.Convert(raster.At(75, 2)).(color.RGBA)
	bottom := color.RGBAModel.Convert(raster.At(75, 87)).(color.RGBA)
	if top.B < 240 || bottom.R < 240 {
		t.Fatalf("渐变未沿图层指定方向绘制: %v / %v", top, bottom)
	}
	frame.Draws[0].Gradient.Transform = [6]float32{1, 0, 0, 0, 1, 0}
	for _, variant := range []uint8{figrender.GradientRadial, figrender.GradientAngular, figrender.GradientDiamond} {
		frame.Draws[0].Gradient.Kind = variant
		if _, err := renderer.PNG(ctx, frame); err != nil {
			t.Fatalf("渐变类型 %d 绘制失败: %v", variant, err)
		}
	}
}

func TestNativeFrameClipsAndCompositesChildrenTogether(t *testing.T) {
	ctx := t.Context()
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以加载原生画布")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	doc, err := figcodec.NewDocument(ctx, "Clips")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	opacity := float32(.5)
	parent, err := doc.AddLayer(ctx, figcodec.LayerSpec{
		Kind: "FRAME", Parent: page, Bounds: figcodec.Bounds{X: 12, Y: 12, Width: 40, Height: 40},
		Clips: true, Opacity: &opacity,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []float32{0, 15} {
		_, err := doc.AddLayer(ctx, figcodec.LayerSpec{
			Kind: "RECTANGLE", Parent: parent, Bounds: figcodec.Bounds{X: x, Width: 55, Height: 40},
			Solid: &figcodec.Color{A: 1},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	frame, err := Frame(ctx, doc, page, Viewport{Bounds: figcodec.Bounds{Width: 100, Height: 100}, Width: 100, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	output, err := renderer.PNG(ctx, frame)
	if err != nil {
		t.Fatal(err)
	}
	raster, err := png.Decode(bytes.NewReader(output))
	if err != nil {
		t.Fatal(err)
	}
	left := color.GrayModel.Convert(raster.At(20, 25)).(color.Gray)
	overlap := color.GrayModel.Convert(raster.At(40, 25)).(color.Gray)
	outside := color.GrayModel.Convert(raster.At(55, 25)).(color.Gray)
	if left != overlap || left.Y < 125 || left.Y > 129 || outside.Y != 255 {
		t.Fatalf("原生容器裁切或透明合成不符: 单层 %v, 重叠 %v, 外部 %v", left, overlap, outside)
	}
}

func TestNativePathWindingRule(t *testing.T) {
	ctx := t.Context()
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以加载原生画布")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	var commands []byte
	for _, contour := range [][4][2]float32{{{10, 10}, {80, 10}, {80, 80}, {10, 80}}, {{25, 25}, {65, 25}, {65, 65}, {25, 65}}} {
		for i, p := range contour {
			op := byte(2)
			if i == 0 {
				op = 1
			}
			commands = append(commands, op)
			commands = binary.LittleEndian.AppendUint32(commands, math.Float32bits(p[0]))
			commands = binary.LittleEndian.AppendUint32(commands, math.Float32bits(p[1]))
		}
		commands = append(commands, 0)
	}
	output, err := renderer.PNG(ctx, figrender.Frame{
		Width: 100, Height: 100, BackgroundARGB: 0xffffffff,
		Draws: []figrender.Draw{{Op: figrender.Path, Transform: [6]float32{1, 0, 0, 0, 1, 0},
			Encoded: commands, ARGB: 0xff000000, EvenOdd: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	raster, err := png.Decode(bytes.NewReader(output))
	if err != nil {
		t.Fatal(err)
	}
	inner := color.GrayModel.Convert(raster.At(45, 45)).(color.Gray)
	outer := color.GrayModel.Convert(raster.At(15, 15)).(color.Gray)
	if inner.Y != 255 || outer.Y != 0 {
		t.Fatalf("原生路径奇偶填充不符: %v / %v", inner, outer)
	}
}
