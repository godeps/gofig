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

	"github.com/godeps/gofig/render"
)

func TestCanvasVariableFontCoordinatesRoundTrip(t *testing.T) {
	font, err := filepath.Abs("../testdata/fonts/InterVariable.ttf")
	if err != nil {
		t.Fatal(err)
	}
	rr, err := render.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer rr.Close()
	open := func(b Backend, file string) (Session, string) {
		t.Helper()
		out := t.TempDir()
		s, _, err := b.Open(t.Context(), Spec{RunID: "font-axes", OutputDir: out, InputPath: file, MaxSteps: 12})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Close)
		return s, out
	}
	preview := func(s Session) image.Image {
		t.Helper()
		r := nativeCall(t, s, Command{Action: "preview"})
		raw, err := base64.StdEncoding.DecodeString(r.Image.Base64)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	tool := func(s Session, name string, args map[string]any) Reply {
		t.Helper()
		data, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		r := nativeCall(t, s, Command{Action: "tool", Name: name, Args: jsontext.Value(data)})
		var result map[string]any
		if err := json.Unmarshal([]byte(r.Text), &result); err != nil || result["error"] != nil {
			t.Fatalf("%s: %v %s", name, err, r.Text)
		}
		return r
	}
	drive := func(b Backend) ([]image.Image, string) {
		s, out := open(b, "")
		jsx := `<Frame name="Fonts" w={280} h={92} bg="#fff"><Text name="Label" w={265} h={80} font="Inter" size={42} color="#163258" textAutoResize="none" fontOpticalSizing="none" fontVariations={{wght:625,opsz:17}}>Variable font</Text></Frame>`
		tool(s, "render", map[string]any{"jsx": jsx})
		before := preview(s)
		found := tool(s, "find_nodes", map[string]any{"name": "Label"})
		var data struct{ Nodes []struct{ ID string } }
		if err := json.Unmarshal([]byte(found.Text), &data, json.MatchCaseInsensitiveNames(true)); err != nil || len(data.Nodes) != 1 {
			t.Fatal(found.Text, err)
		}
		value := tool(s, "get_jsx", map[string]any{"id": data.Nodes[0].ID})
		var exported nativeJSXReply
		if err := json.Unmarshal([]byte(value.Text), &exported); err != nil {
			t.Fatal(err)
		}
		layer, err := parseDesignJSX(exported.JSX)
		if err != nil {
			t.Fatal(err)
		}
		axes, _ := layer.props["fontVariations"].(map[string]any)
		if axes["wght"] != float64(625) || axes["opsz"] != float64(17) || layer.props["fontOpticalSizing"] != "none" {
			t.Fatalf("JSX 字体轴与光学字号 %v", layer.props)
		}
		tool(s, "set_text", map[string]any{"id": data.Nodes[0].ID, "text": "Changed axes"})
		after := preview(s)
		final := nativeCall(t, s, Command{Action: "finalize"})
		return []image.Image{before, after}, filepath.Join(out, final.Output.Path)
	}
	compare := func(a, b image.Image) {
		t.Helper()
		if a.Bounds() != b.Bounds() {
			t.Fatalf("字体画幅不同 %v %v", a.Bounds(), b.Bounds())
		}
		mae, above := imageChannelDifference(a, b)
		if mae > .6 || above > .006 {
			t.Fatalf("字体轴像素不符 MAE %.4f 差异 %.5f", mae, above)
		}
	}
	goBackend := Native{Renderer: rr, Font: "Inter"}
	images, file := drive(goBackend)
	goReopened, _ := open(goBackend, file)
	compare(preview(goReopened), images[1])
	if exe := os.Getenv("GOFIG_TEST_TS_WORKER"); exe != "" {
		legacy := Local{Executable: exe}
		refs, referenceFile := drive(legacy)
		for i := range images {
			compare(images[i], refs[i])
		}
		fromGo, _ := open(legacy, file)
		compare(preview(fromGo), refs[1])
		fromTS, _ := open(goBackend, referenceFile)
		compare(preview(fromTS), refs[1])
	}
}
