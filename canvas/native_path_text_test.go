//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
	"github.com/godeps/gofig/render"
)

// 为圆弧文字原稿指定发布版可加载的字体，保留路径、旋转字形和描边。
func curvedTextFixture(t *testing.T) string {
	t.Helper()
	ctx := t.Context()
	f, err := os.Open("../testdata/fixtures/circle-text.fig")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	archive, err := codec.OpenArchive(f, stat.Size())
	if err != nil {
		t.Fatal(err)
	}
	canvas, err := archive.ReadCanvas(ctx)
	if err != nil {
		t.Fatal(err)
	}
	schema, err := kiwi.DecodeSchema(ctx, canvas.Schema)
	if err != nil {
		t.Fatal(err)
	}
	message, err := schema.Message("Message")
	if err != nil {
		t.Fatal(err)
	}
	var records [][]byte
	edited := 0
	err = message.ScanRecordArray(ctx, canvas.Data, "nodeChanges", func(def *kiwi.Definition, raw []byte, fields []kiwi.EncodedField) error {
		for _, v := range fields {
			if v.Field.Name != "type" {
				continue
			}
			kind, e := v.Field.DecodeValue(ctx, v.Data, 4)
			if e != nil {
				return e
			}
			if kind != "TEXT_PATH" {
				continue
			}
			font, e := def.Field("fontName").EncodeValue(ctx, map[string]any{"family": "Inter", "style": "Regular", "postscript": "Inter-Regular"})
			if e != nil {
				return e
			}
			raw, e = def.Rewrite(ctx, raw, map[string][]byte{"fontName": font})
			if e != nil {
				return e
			}
			edited++
		}
		records = append(records, raw)
		return nil
	}, func(*kiwi.Field, []byte) error { return nil })
	if err != nil || edited != 1 {
		t.Fatalf("修改路径文字字体 %d, %v", edited, err)
	}
	encoded, err := message.Field("nodeChanges").EncodeRecords(records)
	if err != nil {
		t.Fatal(err)
	}
	canvas.Data, err = message.Rewrite(ctx, canvas.Data, map[string][]byte{"nodeChanges": encoded})
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "lettering.fig")
	out, err := os.Create(dest)
	if err != nil {
		t.Fatal(err)
	}
	err = archive.WriteCanvas(ctx, out, canvas)
	closeErr := out.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("写入路径文字稿 %v %v", err, closeErr)
	}
	return dest
}

func TestNativePathTextEditAndReopen(t *testing.T) {
	for _, markdown := range []bool{false, true} {
		name := "literal"
		if markdown {
			name = "markdown"
		}
		t.Run(name, func(t *testing.T) { checkNativePathText(t, markdown) })
	}
}

func checkNativePathText(t *testing.T, markdown bool) {
	font, err := filepath.Abs("../testdata/fonts/InterVariable.ttf")
	if err != nil {
		t.Fatal(err)
	}
	rr, err := render.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer rr.Close()
	native := Native{Renderer: rr, Font: "Inter"}
	source := curvedTextFixture(t)
	open := func(backend Backend, file string) (Session, string) {
		t.Helper()
		out := t.TempDir()
		s, _, err := backend.Open(t.Context(), Spec{RunID: "curved-lettering", InputPath: file, OutputDir: out, SelectionIDs: []string{"0:7"}, MaxSteps: 10})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Close)
		return s, out
	}
	export := func(s Session) image.Image {
		t.Helper()
		r := nativeCall(t, s, Command{Action: "tool", Name: "export_image", Args: jsontext.Value(`{"ids":["0:7"],"format":"PNG"}`)})
		b, err := base64.StdEncoding.DecodeString(r.Image.Base64)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	edit := Command{Action: "tool", Name: "set_text", Args: jsontext.Value(`{"id":"0:7","text":"Curved design proof"}`)}
	if markdown {
		edit.Args = jsontext.Value(`{"id":"0:7","text":"**Curved** design proof","markdown":true}`)
	}
	s, out := open(native, source)
	assertJSX := func(s Session) {
		t.Helper()
		r := nativeCall(t, s, Command{Action: "tool", Name: "get_jsx", Args: jsontext.Value(`{"id":"0:7"}`)})
		var result nativeJSXReply
		if err := json.Unmarshal([]byte(r.Text), &result); err != nil {
			t.Fatal(err)
		}
		element, err := parseDesignJSX(result.JSX)
		if err != nil || element.tag != "Text" || element.text != "ArnoCoenen.art" || element.props["strokeWidth"] != float64(4) {
			t.Fatalf("路径文字 JSX 缺少文字或样式: %s %v", r.Text, err)
		}
	}
	assertJSX(s)
	before := export(s)
	nativeCall(t, s, edit)
	after := export(s)
	if before.Bounds() != image.Rect(0, 0, 545, 562) || after.Bounds() != before.Bounds() {
		t.Fatalf("路径文字取景变化 %v %v", before.Bounds(), after.Bounds())
	}
	if d, _ := imageChannelDifference(before, after); d < 1 {
		t.Fatal("修改文字没有改变图像")
	}
	nativeCall(t, s, Command{Action: "preview"})
	saved := nativeCall(t, s, Command{Action: "finalize"})
	path := filepath.Join(out, saved.Output.Path)
	restored, _ := open(native, path)
	compare := func(actual, want image.Image) {
		t.Helper()
		if actual.Bounds() != want.Bounds() {
			t.Fatalf("路径文字导出大小 %v %v", actual.Bounds(), want.Bounds())
		}
		mean, above := imageChannelDifference(actual, want)
		if mean > .15 || above > .001 {
			t.Fatalf("路径文字笔画发生变化 MAE=%.3f 比例=%.5f", mean, above)
		}
	}
	compare(export(restored), after)
	if exe := os.Getenv("GOFIG_TEST_TS_WORKER"); exe != "" {
		reference, tsOut := open(Local{Executable: exe}, source)
		assertJSX(reference)
		compare(export(reference), before)
		nativeCall(t, reference, edit)
		compare(export(reference), after)
		other, _ := open(Local{Executable: exe}, path)
		compare(export(other), after)
		nativeCall(t, reference, Command{Action: "preview"})
		tsFile := nativeCall(t, reference, Command{Action: "finalize"})
		tsPath := filepath.Join(tsOut, tsFile.Output.Path)
		tsReopened, _ := open(Local{Executable: exe}, tsPath)
		goReopened, _ := open(native, tsPath)
		compare(export(goReopened), export(tsReopened))
	}
}
