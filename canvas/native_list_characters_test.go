//go:build gofig_native && cgo

package canvas

import (
	"encoding/json/v2"
	"image"
	"os"
	"path/filepath"
	"testing"

	"github.com/godeps/gofig/render"
)

// 通过完整工具会话检查首字符和首段传递，以及两种引擎重开后的排版。
func TestCanvasReplaceListCharacters(t *testing.T) {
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
	open := func(b Backend, file string) (Session, string) {
		t.Helper()
		dir := t.TempDir()
		s, _, err := b.Open(t.Context(), Spec{RunID: "list-assignment", InputPath: file, OutputDir: dir, MaxSteps: 12})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Close)
		return s, dir
	}
	call := func(s Session, name string, args map[string]any) Reply {
		t.Helper()
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		return nativeCall(t, s, Command{Action: "tool", Name: name, Args: raw})
	}
	preview := func(s Session) image.Image {
		t.Helper()
		return decodeOccurrenceExport(t, nativeCall(t, s, Command{Action: "preview"}), "PNG")
	}
	drive := func(b Backend) (image.Image, string) {
		t.Helper()
		s, dir := open(b, "")
		call(s, "render", map[string]any{"jsx": `<Frame w={220} h={146} bg="#fff"><Text name="List" x={32} y={12} w={170} h={119} textAutoResize="none" size={18} lineHeight={24} hangingList><Paragraph list="unordered"><Span weight="bold" color="#8C1936">First</Span> item</Paragraph><Paragraph list="ordered" level={2}>Second</Paragraph></Text></Frame>`})
		found := call(s, "find_nodes", map[string]any{"name": "List"})
		var result struct{ Nodes []struct{ ID string } }
		if err := json.Unmarshal([]byte(found.Text), &result, json.MatchCaseInsensitiveNames(true)); err != nil || len(result.Nodes) != 1 {
			t.Fatalf("列表查询 %s / %v", found.Text, err)
		}
		call(s, "set_text", map[string]any{"id": result.Nodes[0].ID, "text": "Delta\nEcho\nFoxtrot"})
		view := preview(s)
		saved := nativeCall(t, s, Command{Action: "finalize"})
		return view, filepath.Join(dir, saved.Output.Path)
	}
	compare := func(a, b image.Image) {
		t.Helper()
		if a.Bounds() != b.Bounds() {
			t.Fatalf("列表画幅 %v / %v", a.Bounds(), b.Bounds())
		}
		mean, above := imageChannelDifference(a, b)
		if mean > .6 || above > .006 {
			t.Fatalf("列表文本和序号 MAE %.3f, >16 %.5f", mean, above)
		}
	}
	view, file := drive(native)
	reopened, _ := open(native, file)
	compare(view, preview(reopened))
	if exe := os.Getenv("GOFIG_TEST_TS_WORKER"); exe != "" {
		legacy := Local{Executable: exe}
		want, tsFile := drive(legacy)
		compare(view, want)
		ts, _ := open(legacy, file)
		compare(preview(ts), want)
		goSession, _ := open(native, tsFile)
		compare(preview(goSession), want)
	}
}
