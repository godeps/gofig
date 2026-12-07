//go:build gofig_native && cgo

package canvas

import (
	"encoding/json/v2"
	"fmt"
	"image"
	"image/color"
	"path/filepath"
	"strings"
	"testing"
)

// 发布版以源图层的原生填充录制图案。另三个有意使用相同颜色的图层
// 核对无源图案和两个自定义类别的底色回退，同时保留可编辑的原始类型。
func TestPublishedPatternNoiseAndCustomPaints(t *testing.T) {
	h := newPublishedPaintRPC(t)
	type sample struct {
		frame, archive string
		raster         image.Image
	}
	type layer struct {
		name          string
		x             int
		extra, marker string
	}
	layers := func(source string) []layer {
		return []layer{
			{"Tiled motif", 7, fmt.Sprintf("type:'PATTERN',sourceNodeId:'%s',scale:1.3,patternSpacing:{x:.5,y:.6},patternTileType:'HORIZONTAL_HEXAGONAL',verticalAlignment:'CENTER',horizontalAlignment:'END'", source), "HORIZONTAL_HEXAGONAL"},
			{"No source", 54, "type:'PATTERN'", "PATTERN"},
			{"Noise tint", 100, "type:'NOISE',noiseType:'DUOTONE',density:.23,noiseSize:{x:2,y:4}", "DUOTONE"},
			{"Custom tint", 145, "type:'CUSTOM',customEffectId:'99:1'", "customEffectId"},
		}
	}
	check := func(s Session, label, source string) {
		t.Helper()
		for _, row := range layers(source) {
			id := h.find(s, row.name)
			out := h.call(s, "get_jsx", map[string]any{"id": id})
			var result struct{ JSX string }
			if err := json.Unmarshal([]byte(out.Text), &result, json.MatchCaseInsensitiveNames(true)); err != nil || !strings.Contains(result.JSX, row.marker) {
				t.Fatalf("%s %s 无可编辑的 %s 声明: %.900s", label, row.name, row.marker, out.Text)
			}
			if row.name == "Tiled motif" && (!strings.Contains(result.JSX, source) || !strings.Contains(result.JSX, "patternSpacing")) {
				t.Fatal(label, " 缺少可编辑的图案引用或间距: ", result.JSX)
			}
		}
	}
	paint := func(b Backend, name string) sample {
		t.Helper()
		dir := filepath.Join(h.dir, name)
		s := h.open(b, dir, "")
		defer s.Close()
		h.call(s, "render", map[string]any{"jsx": `<Frame name="Tile panel" w={200} h={128} bg="#ffffff"><Ellipse name="Tile motif" w={6} h={5} fill="#403fe6"/></Frame>`, "x": 0, "y": 0})
		frame, source := h.find(s, "Tile panel"), h.find(s, "Tile motif")
		for _, row := range layers(source) {
			color := "color:{r:.88,g:.16,b:.22,a:.25},opacity:.6"
			if row.name == "Tiled motif" {
				color = "color:{r:.88,g:.16,b:.22,a:1},opacity:1"
			}
			jsx := fmt.Sprintf(`<Rectangle name="%s" x={%d} y={23} w={36} h={40} fills={[{%s,%s,visible:true}]}/>`, row.name, row.x, row.extra, color)
			h.call(s, "render", map[string]any{"jsx": jsx, "parent_id": frame})
		}
		textPattern := fmt.Sprintf(`<Text name="Pattern text" x={7} y={78} w={186} h={42} font="Inter" size={29} fills={[{%s,color:{r:.88,g:.16,b:.22,a:1},opacity:1,visible:true}]}>Tex<Span weight="bold" color="#00cc33">tile</Span></Text>`, layers(source)[0].extra)
		h.call(s, "render", map[string]any{"jsx": textPattern, "parent_id": frame})
		check(s, name, source)
		im := h.export(s, frame, name+"-live")
		preview, err := s.Do(Command{Action: "preview"})
		if err != nil || preview.Error != "" || preview.Image == nil {
			t.Fatalf("%s preview: %v %s", name, err, preview.Error)
		}
		out, err := s.Do(Command{Action: "finalize"})
		if err != nil || out.Error != "" || out.Output.Path == "" {
			t.Fatalf("%s finalize: %v %s", name, err, out.Error)
		}
		return sample{frame, filepath.Join(dir, out.Output.Path), im}
	}
	ref := paint(h.ts, "ts")
	assertPatternPainted(t, ref.raster)
	got := paint(h.native, "go")
	assertPatternPainted(t, got.raster)
	comparePaintSamples(t, ref.raster, got.raster, "图案画板")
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
			currentSource := h.find(s, "Tile motif")
			check(s, label, currentSource)
			im := h.export(s, src.s.frame, label)
			s.Close()
			assertPatternPainted(t, im)
			comparePaintSamples(t, ref.raster, im, label)
		}
	}
}

func assertPatternPainted(t *testing.T, im image.Image) {
	t.Helper()
	if im.Bounds() != image.Rect(0, 0, 200, 128) {
		t.Fatalf("画布尺寸 %v", im.Bounds())
	}
	var blue, gap int
	for y := 23; y < 63; y++ {
		for x := 7; x < 43; x++ {
			c := color.RGBAModel.Convert(im.At(x, y)).(color.RGBA)
			if c.R < 110 && c.G < 110 && c.B > 200 {
				blue++
			}
			if c.R > 248 && c.G > 248 && c.B > 248 {
				gap++
			}
		}
	}
	if blue < 250 || gap < 360 {
		t.Errorf("重复图案的实心蓝色与白色间距不符合源形状: %d / %d", blue, gap)
	}
	var patternedGlyphs, green int
	for y := 78; y < 121; y++ {
		for x := 7; x < 185; x++ {
			c := color.RGBAModel.Convert(im.At(x, y)).(color.RGBA)
			if c.B > 200 && c.R < 110 && c.G < 110 {
				patternedGlyphs++
			}
			if int(c.G) > int(c.B)+70 {
				green++
			}
		}
	}
	if patternedGlyphs < 75 || green > 0 {
		t.Errorf("图案文字含 %d 个蓝色字形像素、%d 个失去图案的绿色字形", patternedGlyphs, green)
	}
	for _, x := range []int{55, 101, 146} {
		c := color.RGBAModel.Convert(im.At(x, 31)).(color.RGBA)
		if absPaintChannel(c.R, 236) > 1 || absPaintChannel(c.G, 127) > 1 || absPaintChannel(c.B, 136) > 1 || c.A != 255 {
			t.Errorf("x=%d 的回退底色 %v", x, c)
		}
	}
}
