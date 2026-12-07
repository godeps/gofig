//go:build gofig_native && cgo

package canvas

import (
	"fmt"
	"image"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublishedLayerBlendModes(t *testing.T) {
	h := newPublishedPaintRPC(t)
	var jsx strings.Builder
	jsx.WriteString(`<Frame name="Blend board" w={180} h={100} bg="#6c4f80">`)
	modes := []string{"darken", "multiply", "color_burn", "lighten", "screen", "color_dodge", "overlay", "soft_light", "hard_light", "difference", "exclusion", "hue", "saturation", "color", "luminosity", "linear_burn", "linear_dodge"}
	for i, mode := range modes {
		fmt.Fprintf(&jsx, `<Frame name="%s" x={%d} y={%d} w={18} h={26} opacity={0.72} blendMode="%s" bg="#edba50"><Rectangle x={2} y={6} w={14} h={16} bg="#2384bc"/></Frame>`, mode, (i%9)*20, (i/9)*32, mode)
	}
	// 两个阴影分别与背景、图层填充混合。数值通道避免依赖 CSS 解析。
	for i, mode := range []string{"MULTIPLY", "COLOR_DODGE", "DIFFERENCE", "SCREEN"} {
		fmt.Fprintf(&jsx, `<Rectangle name="Shaded %s" x={%d} y={66} w={25} h={20} bg="#e6ad30" effects={[
			{type:"DROP_SHADOW",radius:2,spread:0,visible:true,offset:{x:7,y:5},color:{r:0.1,g:0.8,b:0.3,a:0.9},blendMode:"%s",showShadowBehindNode:false},
			{type:"INNER_SHADOW",radius:2,spread:0,visible:true,offset:{x:4,y:2},color:{r:0.8,g:0.2,b:0.55,a:0.9},blendMode:"%s"}
		]}/>`, mode, 3+i*42, mode, mode)
	}
	jsx.WriteString("</Frame>")
	type sample struct {
		file, id string
		im       image.Image
	}
	paint := func(b Backend, name string) sample {
		out := filepath.Join(h.dir, name)
		s := h.open(b, out, "")
		defer s.Close()
		h.call(s, "render", map[string]any{"jsx": jsx.String()})
		id := h.find(s, "Blend board")
		im := h.export(s, id, name+"-live")
		nativeCall(t, s, Command{Action: "preview"})
		saved := nativeCall(t, s, Command{Action: "finalize"})
		return sample{filepath.Join(out, saved.Output.Path), id, im}
	}
	ref, candidate := paint(h.ts, "ts"), paint(h.native, "go")
	if ref.im.At(6, 11) == ref.im.At(26, 11) && ref.im.At(6, 11) == ref.im.At(46, 11) {
		t.Fatal("基准图没有绘出不同的混合效果")
	}
	comparePaintSamples(t, ref.im, candidate.im, "新建混合图层")
	for i, v := range []sample{ref, candidate} {
		for j, b := range []Backend{h.ts, h.native} {
			name := fmt.Sprintf("reopen-%d-%d", i, j)
			s := h.open(b, filepath.Join(h.dir, name), v.file, v.id)
			im := h.export(s, v.id, name)
			s.Close()
			comparePaintSamples(t, ref.im, im, name)
		}
	}
}
