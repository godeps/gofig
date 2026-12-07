//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/godeps/gofig/render"
)

func TestDefaultPageReviewIncludesRotatedFrame(t *testing.T) {
	root := "../testdata"
	font, err := filepath.Abs(filepath.Join(root, "fonts/InterVariable.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	rr, err := render.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer rr.Close()
	source, err := filepath.Abs(filepath.Join(root, "fixtures/variable-override-precedence.fig"))
	if err != nil {
		t.Fatal(err)
	}
	preview := func(b Backend) image.Image {
		t.Helper()
		s, _, err := b.Open(t.Context(), Spec{RunID: "page-review", InputPath: source, OutputDir: t.TempDir(), MaxSteps: 4})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		reply := nativeCall(t, s, Command{Action: "preview"})
		data, err := base64.StdEncoding.DecodeString(reply.Image.Base64)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	picture := preview(Native{Renderer: rr, Font: "Inter"})
	if picture.Bounds() != image.Rect(0, 0, 1024, 733) {
		t.Fatalf("旋转画框未进入整页取景 %v", picture.Bounds())
	}
	if exe := os.Getenv("GOFIG_TEST_TS_WORKER"); exe != "" {
		ref := preview(Local{Executable: exe})
		if ref.Bounds() != picture.Bounds() {
			t.Fatalf("不同的画幅 %v %v", picture.Bounds(), ref.Bounds())
		}
		mean, above := imageChannelDifference(picture, ref)
		if mean > 1 || above > .01 {
			t.Fatalf("页面内容在参考画幅中错位 MAE %.3f 差异 %.4f", mean, above)
		}
	}
}
