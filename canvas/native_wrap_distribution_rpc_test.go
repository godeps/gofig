//go:build gofig_native && cgo

package canvas

import (
	"fmt"
	figcodec "github.com/godeps/gofig/codec"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
)

func TestPublishedWrappedLineDistribution(t *testing.T) {
	h := newPublishedPaintRPC(t)
	doc, err := figcodec.NewDocument(t.Context(), "Wrapped layout")
	if err != nil {
		t.Fatal(err)
	}
	source := nativeSession{ctx: t.Context(), doc: doc, page: doc.Pages()[0]}
	key := renderNativeJSXTest(t, &source, `<Frame name="Wrap" w={64} h={60} bg="#eeeeee"><Rectangle name="One" w={25} h={10} bg="#ff0000"/><Rectangle name="Two" w={25} h={10} bg="#00ff00"/><Rectangle name="Three" w={25} h={10} bg="#0000ff"/><Rectangle name="Four" w={25} h={10} bg="#ff9900"/></Frame>`)
	id, err := figcodec.ParseID(key)
	if err != nil {
		t.Fatal(err)
	}
	data := queryMetadataFixture(t, writeMutationFIG(t, &source), map[figcodec.ID]map[string]any{id: {"stackMode": "HORIZONTAL", "stackWrap": "WRAP", "stackPrimarySizing": "FIXED", "stackCounterSizing": "FIXED", "stackCounterAlignContent": "SPACE_BETWEEN"}})
	input := filepath.Join(h.dir, "wrapped.fig")
	if err := os.WriteFile(input, data, 0600); err != nil {
		t.Fatal(err)
	}
	type sample struct {
		path string
		im   image.Image
	}
	run := func(backend Backend, label string) sample {
		out := filepath.Join(h.dir, label)
		s := h.open(backend, out, input, id.String())
		defer s.Close()
		h.call(s, "set_layout", map[string]any{"id": id.String(), "spacing": 4})
		im := h.export(s, id.String(), label)
		nativeCall(t, s, Command{Action: "preview"})
		result := nativeCall(t, s, Command{Action: "finalize"})
		return sample{filepath.Join(out, result.Output.Path), im}
	}
	ref, goSample := run(h.ts, "ts"), run(h.native, "go")
	if v := color.RGBAModel.Convert(ref.im.At(5, 53)).(color.RGBA); v.B < 200 || v.R > 64 {
		t.Fatalf("正式画布的第二行没有在底部: %v, %v", v, ref.im.Bounds())
	}
	comparePaintSamples(t, ref.im, goSample.im, "写入换行间距")
	for i, v := range []sample{ref, goSample} {
		for j, b := range []Backend{h.ts, h.native} {
			tag := fmt.Sprintf("reopen-%d-%d", i, j)
			s := h.open(b, filepath.Join(h.dir, tag), v.path, id.String())
			im := h.export(s, id.String(), tag)
			s.Close()
			comparePaintSamples(t, ref.im, im, tag)
		}
	}
}
