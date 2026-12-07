//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"path/filepath"
	"strings"
	"testing"
)

// 从两个独立实现分别作画，再交换 FIG 并以单选身份重开；比较产物中的实际像素。
func TestPublishedTextGradientAndImagePaints(t *testing.T) {
	h := newPublishedPaintRPC(t)

	pattern := image.NewNRGBA(image.Rect(0, 0, 64, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 64; x++ {
			c := color.NRGBA{R: 224, B: 158, A: 255}
			if (x/8)%2 == 0 {
				c = color.NRGBA{G: 205, B: 67, A: 255}
			}
			pattern.SetNRGBA(x, y, c)
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, pattern); err != nil {
		t.Fatal(err)
	}
	asset := canvasInput(t, t.TempDir(), "stripes.png", encoded.Bytes())
	type output struct {
		file, frame, plain string
		raster, single     image.Image
	}
	paint := func(b Backend, name string) output {
		t.Helper()
		room := filepath.Join(h.dir, name)
		s := h.open(b, room, "")
		defer s.Close()
		added, err := s.Do(Command{Action: "asset", Reference: &asset})
		var a struct {
			Hash string `json:"imageHash"`
		}
		if err != nil || added.Error != "" || json.Unmarshal([]byte(added.Text), &a) != nil || a.Hash == "" {
			t.Fatalf("导入纹理: %s %v", added.Error, err)
		}
		const gradient = `{type:'GRADIENT_LINEAR',color:{r:0,g:0,b:0,a:1},opacity:1,visible:true,gradientStops:[{position:0,color:{r:1,g:0.1,b:0.1,a:1}},{position:1,color:{r:0.05,g:0.2,b:1,a:1}}],gradientTransform:{m00:1,m01:0,m02:0,m10:0,m11:1,m12:0}}`
		imageFill := fmt.Sprintf(`{type:'IMAGE',color:{r:0,g:0,b:0,a:1},opacity:1,visible:true,imageHash:'%s',imageScaleMode:'FILL'}`, a.Hash)
		jsx := fmt.Sprintf(`<Frame name="Text paint review" w={280} h={254} bg="#ffffff">
<Text name="Gradient edit" x={12} y={6} w={252} h={46} font="Inter" size={34} color="#111111">BANANAS</Text>
<Text name="Gradient spans" x={12} y={52} w={145} h={46} font="Inter" size={30} fills={[%s]}>Pa<Span weight="bold" color="#00cc33">int</Span> AV</Text>
<Text name="Image text" x={12} y={100} w={248} h={43} font="Inter" size={30} fills={[%s]}>IMAGE <Span weight="bold">AV</Span></Text>
<Text name="Rotated text" x={26} y={160} w={206} h={42} rotate={6} font="Inter" size={28} textDecoration="underline" textDecorationStyle="wavy" textDecorationColor="currentColor" textDecorationThickness={2.5} textUnderlineOffset={4} textDecorationSkipInk={false} fills={[%s]}>Rotated AV</Text>
<Text name="Run paints" x={12} y={208} w={220} h={40} font="Inter" size={26} color="#334455"><Span fills={[%s]}>One</Span> · <Span fills={[%s]}>Two</Span></Text>
</Frame>`, gradient, imageFill, gradient, gradient, imageFill)
		h.call(s, "render", map[string]any{"jsx": jsx, "x": 0, "y": 0})
		frame, plain := h.find(s, "Text paint review"), h.find(s, "Gradient edit")
		h.call(s, "set_fill", map[string]any{"id": plain, "color": "#fa1919", "color_end": "#1735f0", "gradient": "left-right"})
		raster, single := h.export(s, frame, name+"-live"), h.export(s, plain, name+"-single-live")
		review, err := s.Do(Command{Action: "preview"})
		if err != nil || review.Error != "" || review.Image == nil {
			t.Fatalf("%s 预览 %v %s", name, err, review.Error)
		}
		saved, err := s.Do(Command{Action: "finalize"})
		if err != nil || saved.Error != "" || saved.Output.Path == "" {
			t.Fatalf("%s 保存 %v %s", name, err, saved.Error)
		}
		return output{filepath.Join(room, saved.Output.Path), frame, plain, raster, single}
	}
	reference := paint(h.ts, "ts")
	assertPaintedTextColors(t, reference.raster)
	candidate := paint(h.native, "go")
	assertPaintedTextColors(t, candidate.raster)
	comparePaintSamples(t, reference.raster, candidate.raster, "直接工具编辑")
	for _, source := range []struct {
		name  string
		value output
	}{{"ts", reference}, {"go", candidate}} {
		for _, reader := range []struct {
			name string
			b    Backend
		}{{"ts", h.ts}, {"go", h.native}} {
			label := source.name + "-to-" + reader.name
			s := h.open(reader.b, filepath.Join(h.dir, label), source.value.file, source.value.frame)
			if reader.name == "ts" {
				// 用原发布版 reader 回读两种作者写出的字符填充，避免像素相同但样式已丢失。
				styled := h.find(s, "Run paints")
				reply := h.call(s, "get_jsx", map[string]any{"id": styled})
				if !strings.Contains(reply.Text, "imageHash") || !(strings.Contains(reply.Text, "linearGradient") || strings.Contains(reply.Text, "GRADIENT_LINEAR")) {
					t.Errorf("%s 的字符填充未完整导出: %.1400s", label, reply.Text)
				}
			}
			raster := h.export(s, source.value.frame, label+"-frame")
			s.Close()
			comparePaintSamples(t, reference.raster, raster, label)
			selection := h.open(reader.b, filepath.Join(h.dir, label+"-single"), source.value.file, source.value.plain)
			single := h.export(selection, source.value.plain, label+"-single")
			selection.Close()
			comparePaintSamples(t, reference.single, single, label+"单选")
		}
	}
}

func assertPaintedTextColors(t *testing.T, im image.Image) {
	t.Helper()
	if im.Bounds().Dx() != 280 || im.Bounds().Dy() != 254 {
		t.Fatalf("画板尺寸 %v", im.Bounds())
	}
	for _, row := range []struct {
		minY, maxY int
		image      bool
	}{{0, 49, false}, {50, 98, false}, {100, 148, true}, {149, 199, false}} {
		var warm, cool int
		for y := row.minY; y < row.maxY; y++ {
			for x := 0; x < im.Bounds().Dx(); x++ {
				c := color.NRGBAModel.Convert(im.At(x, y)).(color.NRGBA)
				if c.A < 150 {
					continue
				}
				if row.image {
					if int(c.G) > int(c.R)+65 {
						cool++
					}
					if int(c.R) > int(c.G)+65 {
						warm++
					}
				} else {
					if int(c.R) > int(c.B)+45 {
						warm++
					}
					if int(c.B) > int(c.R)+20 {
						cool++
					}
				}
			}
		}
		if warm < 12 || cool < 12 {
			t.Errorf("文字行 y=%d..%d 未显示两端前景色：%d/%d", row.minY, row.maxY, warm, cool)
		}
	}
}
