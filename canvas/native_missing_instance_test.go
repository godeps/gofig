//go:build gofig_native && cgo

package canvas

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestNativeReviewsDanglingInstance(t *testing.T) {
	backend := maskTestBackend(t)
	seed := newDesignTestSession(t, backend)
	master := renderDesignTest(t, seed, `<Component name="Master" w={100} h={70} />`)[0]
	id := renderDesignTest(t, seed, `<Instance of="`+master.String()+`" w={100} h={70} bg="#40BF20" />`)[0]
	ctx := t.Context()
	if err := seed.doc.Delete(ctx, master); err != nil {
		t.Fatal(err)
	}
	if err := seed.doc.SetSolidFill(ctx, id, figcodec.Color{R: .25, G: .75, B: .125, A: 1}); err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(t.TempDir(), "source.fig")
	file, err := os.Create(input)
	if err != nil {
		t.Fatal(err)
	}
	writeErr, closeErr := seed.doc.Write(ctx, file), file.Close()
	if writeErr != nil || closeErr != nil {
		t.Fatalf("写入测试稿: %v / %v", writeErr, closeErr)
	}
	session, out := openMaskTestSession(t, backend, input, id.String())
	assertImage := func(s Session, width, height int, want color.NRGBA) {
		t.Helper()
		_, png := maskTestExport(t, s, id)
		if png.Bounds() != image.Rect(0, 0, width, height) {
			t.Fatalf("放置的导出尺寸为 %v", png.Bounds())
		}
		for _, pt := range []image.Point{{0, 0}, {width - 1, height - 1}, {width / 2, height / 2}} {
			assertMaskPixel(t, png, pt.X, pt.Y, want, 0)
		}
	}
	assertImage(session, 100, 70, color.NRGBA{R: 64, G: 191, B: 32, A: 255})
	nativeCall(t, session, maskTestCommand(
		"update_node", id.String(), `,"name":"Edited","x":23,"y":29,"width":117,"height":79,"opacity":0.75`,
	))
	nativeCall(t, session, maskTestCommand("set_fill", id.String(), `,"color":"#2060E0"`))
	if reply, err := session.Do(Command{Action: "finalize"}); err != nil || reply.Error == "" {
		t.Fatalf("未审阅的编辑可提交: %v / %v", reply, err)
	}
	nativeCall(t, session, Command{Action: "preview"})
	reply := nativeCall(t, session, Command{Action: "finalize"})
	reopened, _ := openMaskTestSession(t, backend, filepath.Join(out, reply.Output.Path), id.String())
	source, err := reopened.doc.InstanceSource(ctx, id)
	if err != nil || source.MainSymbol != master {
		t.Fatalf("写回的源主组件引用改变: %v / %v", source, err)
	}
	if _, found := reopened.doc.Node(master); found {
		t.Fatal("写回生成了悬空引用的主组件")
	}
	root := readNativeJSXTest(t, reopened, id.String())
	parsed, err := parseDesignJSX(root.JSX)
	if err != nil || root.Name != "Edited" || parsed.tag != "Frame" || len(parsed.children) != 0 ||
		parsed.props["x"] != float64(23) || parsed.props["y"] != float64(29) || parsed.props["opacity"] != .75 {
		t.Fatalf("导出的根 JSX 不符: %s / %v", root.JSX, err)
	}
	assertImage(reopened, 117, 79, color.NRGBA{R: 32, G: 96, B: 224, A: 191})
}
