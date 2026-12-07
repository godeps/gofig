//go:build gofig_native && cgo

package canvas

import (
	"fmt"
	"image"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublishedBackgroundBlurUsesShapeOutline(t *testing.T) {
	h := newPublishedPaintRPC(t)
	var jsx strings.Builder
	jsx.WriteString(`<Frame name="Clipped blur" w={144} h={40} bg="#121212">`)
	for x := 0; x < 144; x += 4 {
		fmt.Fprintf(&jsx, `<Rectangle x={%d} w={2} h={40} bg="#eeeeee"/>`, x)
	}
	effect := `effects={[{type:"BACKGROUND_BLUR",visible:true,radius:6,offset:{x:0,y:0},color:{r:0,g:0,b:0,a:0},spread:0,blendMode:"NORMAL"}]}`
	for _, shape := range []string{
		`<Ellipse name="Oval" x={2} y={2} w={30} h={32}`,
		`<Star x={38} y={2} w={30} h={32} points={5} innerRadius={0.55}`,
		`<Polygon x={74} y={2} w={30} h={32} points={3}`,
		`<Vector x={110} y={2} w={30} h={32} paths={[{data:"M0 0L30 0L30 32L0 32Z M8 8L22 8L22 24L8 24Z",windingRule:"EVENODD"}]}`,
	} {
		jsx.WriteString(shape + " " + effect + ` fills={[]}/>`)
	}
	jsx.WriteString("</Frame>")
	type sample struct {
		file, id string
		im       image.Image
	}
	create := func(backend Backend, tag string) sample {
		dir := filepath.Join(h.dir, tag)
		s := h.open(backend, dir, "")
		defer s.Close()
		h.call(s, "render", map[string]any{"jsx": jsx.String()})
		id := h.find(s, "Clipped blur")
		im := h.export(s, id, tag)
		nativeCall(t, s, Command{Action: "preview"})
		result := nativeCall(t, s, Command{Action: "finalize"})
		return sample{filepath.Join(dir, result.Output.Path), id, im}
	}
	ref, candidate := create(h.ts, "ts"), create(h.native, "go")
	// 椭圆内部的条纹被模糊，轮廓外的条纹保持原有对比度。
	contrast := func(x, y int) int {
		a, _, _, _ := ref.im.At(x, y).RGBA()
		b, _, _, _ := ref.im.At(x+2, y).RGBA()
		d := int(a>>8) - int(b>>8)
		return max(d, -d)
	}
	if contrast(16, 16) > 35 || contrast(0, 0) < 150 {
		t.Fatalf("unexercised backdrop control, center=%d corner=%d", contrast(16, 16), contrast(0, 0))
	}
	comparePaintSamples(t, ref.im, candidate.im, "create")
	for i, v := range []sample{ref, candidate} {
		for j, backend := range []Backend{h.ts, h.native} {
			tag := fmt.Sprintf("reopen-%d-%d", i, j)
			s := h.open(backend, filepath.Join(h.dir, tag), v.file, v.id)
			im := h.export(s, v.id, tag)
			s.Close()
			comparePaintSamples(t, ref.im, im, tag)
		}
	}
}
