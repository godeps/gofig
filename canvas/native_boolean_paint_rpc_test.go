//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"encoding/json/v2"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/godeps/gofig/codec"
)

// The published worker opens this editable FIG, moves an operand and writes its own candidate.
func booleanPaintFixture(t *testing.T, path string) {
	t.Helper()
	ctx := t.Context()
	doc, err := codec.NewDocument(ctx, "Boolean proofs")
	if err != nil {
		t.Fatal(err)
	}
	add := func(layer codec.LayerSpec) codec.ID {
		id, err := doc.AddLayer(ctx, layer)
		if err != nil {
			t.Fatal(layer.Name, err)
		}
		return id
	}
	page := codec.ID{Local: 1}
	white := codec.Color{R: 1, G: 1, B: 1, A: 1}
	blue := codec.Color{R: .13, G: .15, B: .95, A: 1}
	pink := codec.Color{R: .94, G: .09, B: .39, A: 1}
	frame := add(codec.LayerSpec{Parent: page, Kind: "FRAME", Name: "Boolean panel", Bounds: codec.Bounds{Width: 232, Height: 86}, Solid: &white, Clips: true})
	motif := add(codec.LayerSpec{Parent: frame, Kind: "ELLIPSE", Name: "Ink motif", Bounds: codec.Bounds{X: 2, Y: 2, Width: 6, Height: 5}, Solid: &blue})
	pattern := codec.LayerPaint{Paint: codec.Paint{Kind: "PATTERN", Visible: true, Opacity: 1, Color: pink, PatternSource: &motif, PatternSpacingVector: &codec.PaintVector{X: .55, Y: .65}, PatternTileType: "RECTANGULAR", PatternVerticalAlignment: "CENTER", PatternHorizontalAlignment: "CENTER"}}
	tile := image.NewNRGBA(image.Rect(0, 0, 12, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 12; x++ {
			c := color.NRGBA{R: 20, G: 190, B: 106, A: 255}
			if x >= 6 {
				c = color.NRGBA{R: 251, G: 158, B: 14, A: 255}
			}
			tile.SetNRGBA(x, y, c)
		}
	}
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, tile); err != nil {
		t.Fatal(err)
	}
	picture := codec.LayerPaint{Paint: codec.Paint{Kind: "IMAGE", Visible: true, Opacity: 1, ImageMode: "FILL"}, ImageData: pngData.Bytes()}
	gradient := codec.LayerPaint{Paint: codec.Paint{Kind: "GRADIENT_LINEAR", Visible: true, Opacity: 1, Gradient: &codec.Gradient{Transform: [6]float32{1, 0, 0, 0, 1, 0}, Stops: []codec.ColorStop{{Color: pink}, {Position: 1, Color: blue}}}}}
	border := pattern
	border.Color.A, border.Opacity = .25, .6
	rows := []struct {
		name         string
		x            float32
		fill, stroke codec.LayerPaint
		align        string
	}{
		{"Photo aperture", 12, picture, border, "OUTSIDE"},
		{"Tiled aperture", 88, pattern, picture, "INSIDE"},
		{"Graded aperture", 164, picture, gradient, "CENTER"},
	}
	for _, row := range rows {
		id := add(codec.LayerSpec{Parent: frame, Kind: "BOOLEAN_OPERATION", BooleanOperation: "SUBTRACT", Name: row.name, Bounds: codec.Bounds{X: row.x, Y: 15, Width: 54, Height: 54}, Visual: codec.LayerVisual{Fills: []codec.LayerPaint{row.fill}, Strokes: []codec.LayerPaint{row.stroke}, Stroke: &codec.LayerStroke{Weight: 5, Align: row.align, Join: "ROUND", Cap: "ROUND"}}})
		add(codec.LayerSpec{Parent: id, Kind: "RECTANGLE", Name: row.name + " plate", Bounds: codec.Bounds{Width: 54, Height: 54}, Solid: &blue})
		add(codec.LayerSpec{Parent: id, Kind: "ELLIPSE", Name: row.name + " hole", Bounds: codec.Bounds{X: 15, Y: 13, Width: 25, Height: 28}, Solid: &blue})
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	err = doc.Write(ctx, f)
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
}

func TestPublishedBooleanTexturePaints(t *testing.T) {
	h := newPublishedPaintRPC(t)
	seed := filepath.Join(h.dir, "textured-apertures.fig")
	booleanPaintFixture(t, seed)
	type sample struct {
		archive, frame string
		pixels         image.Image
	}
	write := func(b Backend, name string) sample {
		dir := filepath.Join(h.dir, name)
		s := h.open(b, dir, seed)
		defer s.Close()
		frame := h.find(s, "Boolean panel")
		// A moved operand must invalidate the saved Boolean contour and its stroke outline.
		h.call(s, "update_node", map[string]any{"id": h.find(s, "Photo aperture hole"), "x": 30})
		node := h.call(s, "get_node", map[string]any{"id": h.find(s, "Photo aperture")})
		if !strings.Contains(node.Text, "BOOLEAN_OPERATION") {
			t.Fatalf("%s %s", name, node.Text)
		}
		pixels := h.export(s, frame, name+"-live")
		assertBooleanPaintPixels(t, pixels)
		review, err := s.Do(Command{Action: "preview"})
		if err != nil || review.Error != "" || review.Image == nil {
			t.Fatalf("%s preview %v %s", name, err, review.Error)
		}
		out, err := s.Do(Command{Action: "finalize"})
		if err != nil || out.Error != "" || out.Output.Path == "" {
			t.Fatalf("%s finalize %v %s", name, err, out.Error)
		}
		return sample{filepath.Join(dir, out.Output.Path), frame, pixels}
	}
	ref := write(h.ts, "ts")
	got := write(h.native, "go")
	comparePaintSamples(t, ref.pixels, got.pixels, "图像、图案和渐变的布尔相减")
	for _, src := range []struct {
		name string
		s    sample
	}{{"ts", ref}, {"go", got}} {
		for _, reader := range []struct {
			name string
			b    Backend
		}{{"ts", h.ts}, {"go", h.native}} {
			label := src.name + "-to-" + reader.name
			s := h.open(reader.b, filepath.Join(h.dir, label), src.s.archive, src.s.frame)
			reply := h.call(s, "get_node", map[string]any{"id": h.find(s, "Photo aperture hole")})
			var hole struct {
				X float32 `json:"x"`
				Y float32 `json:"y"`
			}
			if err := json.Unmarshal([]byte(reply.Text), &hole); err != nil || hole.X != 18 || hole.Y != 13 {
				t.Fatalf("%s 的子层局部坐标 %v，解析错误 %v", label, hole, err)
			}
			pixels := h.export(s, src.s.frame, label)
			s.Close()
			assertBooleanPaintPixels(t, pixels)
			comparePaintSamples(t, ref.pixels, pixels, label)
		}
	}
}

func assertBooleanPaintPixels(t *testing.T, im image.Image) {
	t.Helper()
	if im.Bounds() != image.Rect(0, 0, 232, 86) {
		t.Fatalf("布尔画板尺寸 %v", im.Bounds())
	}
	at := func(x, y int) color.RGBA { return color.RGBAModel.Convert(im.At(x, y)).(color.RGBA) }
	white := color.RGBA{255, 255, 255, 255}
	for _, x := range []int{42, 115, 191} {
		if c := at(x, 41); c != white {
			t.Errorf("相减区域 (%d,41) 应是白色，实际 %v", x, c)
		}
	}
	// First shape has image fill and a flat pink outside stroke. The second's
	// image is only on its inset outline, leaving the motif and white gaps inside.
	for _, p := range [][2]int{{18, 23}, {59, 23}, {91, 37}, {139, 37}} {
		c := at(p[0], p[1])
		if p[0] == 18 || p[0] == 91 {
			if c.G < 140 || c.R > 90 {
				t.Errorf("绿色图片 (%v)=%v", p, c)
			}
		} else if c.R < 200 || c.G < 100 || c.B > 100 {
			t.Errorf("橙色图片 (%v)=%v", p, c)
		}
	}
	if c := at(9, 37); absPaintChannel(c.R, 246) > 2 || absPaintChannel(c.G, 116) > 2 || absPaintChannel(c.B, 161) > 2 {
		t.Errorf("图案描边回退色=%v", c)
	}
	var blue, gaps int
	for y := 22; y < 28; y++ {
		for x := 97; x < 134; x++ {
			c := at(x, y)
			if c.R < 100 && c.G < 100 && c.B > 180 {
				blue++
			}
			if c == white {
				gaps++
			}
		}
	}
	if blue < 12 || gaps < 12 {
		t.Errorf("布尔图案实色 %d、间隙 %d", blue, gaps)
	}
}

// 两种引擎打开同一可编辑减去顶层图稿，给椭圆增加五像素外描边并保存。
// 再次打开时只选择这个操作数并移动它。
func TestPublishedStrokedBooleanOperand(t *testing.T) {
	h := newPublishedPaintRPC(t)
	input := filepath.Join(h.dir, "initial.fig")
	booleanPaintFixture(t, input)
	finish := func(s Session, dir string) string {
		t.Helper()
		r, err := s.Do(Command{Action: "preview"})
		if err != nil || r.Error != "" || r.Image == nil {
			t.Fatalf("preview %v %s", err, r.Error)
		}
		r, err = s.Do(Command{Action: "finalize"})
		if err != nil || r.Error != "" || r.Output.Path == "" {
			t.Fatalf("finalize %v %s", err, r.Error)
		}
		return filepath.Join(dir, r.Output.Path)
	}
	type result struct {
		archive, frame, operand string
		before, stroked, moved  image.Image
	}
	write := func(b Backend, name string) result {
		first := filepath.Join(h.dir, name+"-stroke")
		s := h.open(b, first, input)
		defer s.Close()
		frame, operand := h.find(s, "Boolean panel"), h.find(s, "Photo aperture hole")
		before := h.export(s, frame, name+"-before")
		h.call(s, "set_stroke", map[string]any{"id": operand, "color": "#2100bb", "weight": 5, "align": "OUTSIDE"})
		stroked := h.export(s, frame, name+"-band")
		stored := finish(s, first)
		dir := filepath.Join(h.dir, name+"-move")
		move := h.open(b, dir, stored, operand)
		defer move.Close()
		h.call(move, "update_node", map[string]any{"id": operand, "x": 35})
		out := finish(move, dir)
		reopen := h.open(b, filepath.Join(h.dir, name+"-read"), out, frame)
		defer reopen.Close()
		moved := h.export(reopen, frame, name+"-moved")
		return result{out, frame, operand, before, stroked, moved}
	}
	ref := write(h.ts, "ts")
	got := write(h.native, "go")
	check := func(im image.Image, x int, white bool) {
		t.Helper()
		c := color.RGBAModel.Convert(im.At(x, 42)).(color.RGBA)
		if (c == (color.RGBA{255, 255, 255, 255})) != white {
			t.Fatalf("hole at %d: white=%t, got %v", x, white, c)
		}
	}
	// 原孔位于 x=27..52，孔内侧有五像素粉色边。
	// 外扩五像素后 x=29 变白；移动到容器 x=35 后，x=29 应重新露出材料，x=55 显示白底。
	for _, sample := range []result{ref, got} {
		check(sample.before, 29, false)
		check(sample.stroked, 29, true)
		check(sample.moved, 29, false)
		check(sample.moved, 55, true)
	}
	comparePaintSamples(t, ref.stroked, got.stroked, "stroked Boolean operand")
	for _, src := range []struct {
		name string
		r    result
	}{{"ts", ref}, {"go", got}} {
		for _, reader := range []struct {
			name string
			b    Backend
		}{{"ts", h.ts}, {"go", h.native}} {
			label := src.name + "-to-" + reader.name
			s := h.open(reader.b, filepath.Join(h.dir, label), src.r.archive, src.r.frame)
			reply := h.call(s, "get_node", map[string]any{"id": src.r.operand})
			var info struct {
				X       float32 `json:"x"`
				Strokes []struct {
					Type string `json:"type"`
				} `json:"strokes"`
			}
			if err := json.Unmarshal([]byte(reply.Text), &info); err != nil || info.X != 23 || len(info.Strokes) != 1 || info.Strokes[0].Type != "SOLID" {
				t.Fatalf("%s operand properties: %s / %v", label, reply.Text, err)
			}
			im := h.export(s, src.r.frame, label)
			s.Close()
			check(im, 29, false)
			check(im, 55, true)
			comparePaintSamples(t, ref.moved, im, label)
		}
	}
}

// 矩形区域加开放尾边的矢量，区域按所选方向描边，尾边保持居中。
func TestPublishedBooleanVectorStrokeCoverage(t *testing.T) {
	h := newPublishedPaintRPC(t)
	doc, err := codec.NewDocument(t.Context(), "Vector bands")
	if err != nil {
		t.Fatal(err)
	}
	add := func(l codec.LayerSpec) codec.ID {
		t.Helper()
		id, err := doc.AddLayer(t.Context(), l)
		if err != nil {
			t.Fatal(l.Name, err)
		}
		return id
	}
	white := codec.Color{R: 1, G: 1, B: 1, A: 1}
	green := codec.Color{R: .1, G: .7, B: .2, A: 1}
	frame := add(codec.LayerSpec{Parent: doc.Pages()[0], Kind: "FRAME", Name: "Vector samples", Bounds: codec.Bounds{Width: 116, Height: 56}, Solid: &white, Clips: true})
	seq := []codec.VectorVertex{}
	for _, p := range [][2]float64{{0, 0}, {20, 0}, {20, 20}, {0, 20}, {20, 10}, {40, 10}} {
		seq = append(seq, codec.VectorVertex{VectorPoint: codec.VectorPoint{X: p[0], Y: p[1]}})
	}
	regions := []codec.VectorRegion{{WindingRule: "NONZERO", Loops: [][]uint32{{0, 1, 2, 3}}}}
	closed := codec.VectorNetwork{Vertices: seq, Segments: []codec.VectorSegment{{Start: 0, End: 1}, {Start: 1, End: 2}, {Start: 2, End: 3}, {Start: 3, End: 0}, {Start: 4, End: 5}}, Regions: regions}
	open := codec.VectorNetwork{Vertices: []codec.VectorVertex{{VectorPoint: codec.VectorPoint{X: 0, Y: 0}}, {VectorPoint: codec.VectorPoint{X: 20, Y: 0}}, {VectorPoint: codec.VectorPoint{X: 20, Y: 20}}}, Segments: []codec.VectorSegment{{Start: 0, End: 1}, {Start: 1, End: 2}}}
	for _, row := range []struct {
		name string
		x, w float32
		net  *codec.VectorNetwork
	}{{"Region and tail", 12, 40, &closed}, {"Open angle", 75, 20, &open}} {
		op := add(codec.LayerSpec{Parent: frame, Kind: "BOOLEAN_OPERATION", Name: row.name + " operation", Bounds: codec.Bounds{X: row.x, Y: 16, Width: row.w, Height: 20}, Solid: &green})
		// 初始描边为开放矢量提供可参与布尔运算的面积。
		ink := codec.LayerPaint{Paint: codec.Paint{Kind: "SOLID", Color: green, Opacity: 1, Visible: true}}
		add(codec.LayerSpec{Parent: op, Kind: "VECTOR", Name: row.name, Bounds: codec.Bounds{Width: row.w, Height: 20}, Vector: row.net, Visual: codec.LayerVisual{Strokes: []codec.LayerPaint{ink}, Stroke: &codec.LayerStroke{Weight: 1, Align: "CENTER", Cap: "NONE", Join: "MITER"}}})
	}
	seed := filepath.Join(h.dir, "seed.fig")
	f, err := os.Create(seed)
	if err != nil {
		t.Fatal(err)
	}
	err = doc.Write(t.Context(), f)
	ce := f.Close()
	if err != nil || ce != nil {
		t.Fatal(err, ce)
	}
	type vectorSample struct {
		image image.Image
		path  string
	}
	paint := func(b Backend, name string) vectorSample {
		s := h.open(b, filepath.Join(h.dir, name), seed)
		defer s.Close()
		for _, layer := range []string{"Region and tail", "Open angle"} {
			h.call(s, "set_stroke", map[string]any{"id": h.find(s, layer), "color": "#ff00dd", "weight": 6, "align": "OUTSIDE"})
		}
		im := h.export(s, h.find(s, "Vector samples"), name+"-coverage")
		r, err := s.Do(Command{Action: "preview"})
		if err != nil || r.Error != "" || r.Image == nil {
			t.Fatal(name, " preview: ", err, r.Error)
		}
		r, err = s.Do(Command{Action: "finalize"})
		if err != nil || r.Error != "" || r.Output.Path == "" {
			t.Fatal(name, " save: ", err, r.Error)
		}
		return vectorSample{im, filepath.Join(h.dir, name, r.Output.Path)}
	}
	ref := paint(h.ts, "ts")
	got := paint(h.native, "go")
	for _, im := range []image.Image{ref.image, got.image} {
		// 修改描边会使图层重新计算紧边界；可见像素应保持对应的画布位置。
		for _, point := range []struct {
			x, y int
			ink  bool
		}{{9, 24, true}, {18, 24, false}, {47, 26, true}, {47, 31, false}, {85, 15, true}, {86, 29, false}, {94, 27, true}} {
			c := color.RGBAModel.Convert(im.At(point.x, point.y)).(color.RGBA)
			if actual := int(c.G) > int(c.R)+50; actual != point.ink {
				t.Errorf("(%d,%d)=%v, expected coverage %t", point.x, point.y, c, point.ink)
			}
		}
	}
	comparePaintSamples(t, ref.image, got.image, "vector region band, centered tail and open path")
	for _, source := range []struct {
		name   string
		sample vectorSample
	}{{"ts", ref}, {"go", got}} {
		for _, reader := range []struct {
			name string
			b    Backend
		}{{"ts", h.ts}, {"go", h.native}} {
			label := source.name + "-to-" + reader.name
			s := h.open(reader.b, filepath.Join(h.dir, label), source.sample.path)
			image := h.export(s, h.find(s, "Vector samples"), label)
			s.Close()
			comparePaintSamples(t, ref.image, image, label)
		}
	}
}
