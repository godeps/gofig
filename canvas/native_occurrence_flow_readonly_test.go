//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	figrender "github.com/godeps/gofig/render"
)

func TestNativeReadOnlyArchivedOccurrenceFlow(t *testing.T) {
	dir, manifest := os.Getenv("PEEK_FIG_OCCURRENCE_FLOW_REFERENCE"), os.Getenv("GOFIG_TEST_FONT_MANIFEST")
	if dir == "" || manifest == "" {
		t.Skip("设置已发布的 nested-flow 样本目录和字体清单")
	}
	fonts, _, err := figrender.LoadFontManifest(manifest, "Inter")
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := figrender.NewRenderer(fonts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)

	const owner, sibling, master = "2136024528:7", "2136024528:11", "2136024528:3"
	const textID, rectID = "2136024528:5", "2136024528:6"
	const label, rect = owner + "/" + textID, owner + "/" + rectID
	const markdown = "# Head\n\n- A **long** item that wraps under the limited width"
	input := filepath.Join(dir, "edit", "output.fig")
	before, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	baseline := openInstanceStructure(t, renderer, filepath.Join(dir, "author", "output.fig"), owner)
	archived := openInstanceStructure(t, renderer, input, owner)
	getNode := func(s *nativeSession, id string) map[string]any {
		t.Helper()
		return runMutation(t, s, "get_node", fmt.Sprintf(`{"id":%q,"depth":2}`, id))
	}
	if got := getNode(baseline, rect)["y"]; got != float64(39) {
		t.Fatalf("原始矩形 y=%v", got)
	}
	if got := getNode(archived, rect)["y"]; got != float64(203) {
		t.Fatalf("TS 归档直接打开后矩形 y=%v，期望 203", got)
	}
	if got := getNode(archived, label)["height"]; got != float64(198) {
		t.Fatalf("TS 归档的文字高度=%v，期望 198", got)
	}
	ids := instanceStructureIDs(t, owner, sibling, master, textID, rectID)
	stored, err := archived.doc.InstanceGeometry(t.Context(), ids[0])
	if err != nil {
		t.Fatal(err)
	}
	if tr := stored.Derived[rectID].Transform; tr == nil || tr[5] != 39 {
		t.Fatalf("原始派生矩形位置已变化: %v", tr)
	}
	if got := getNode(archived, rectID)["y"]; got != float64(39) {
		t.Fatalf("主组件矩形 y=%v", got)
	}
	control := openInstanceStructure(t, renderer, input, sibling)
	if got := getNode(control, sibling+"/"+rectID)["y"]; got != float64(39) {
		t.Fatalf("相邻实例矩形 y=%v", got)
	}
	if !reflect.DeepEqual(instanceStructureRecords(t, baseline.doc, ids[1:]...), instanceStructureRecords(t, archived.doc, ids[1:]...)) {
		t.Fatal("相邻实例或主组件记录不一致")
	}

	// 从未编辑的原稿生成独立的 Go 归档，比较各读取入口及实际绘制。
	runMutation(t, baseline, "set_text", fmt.Sprintf(`{"id":%q,"text":%q,"markdown":true}`, label, markdown))
	goSaved := reopenInstanceStructure(t, baseline, renderer, owner)
	if err := os.WriteFile(filepath.Join(t.ArtifactDir(), "go-output.fig"), writeMutationFIG(t, goSaved), 0600); err != nil {
		t.Fatal(err)
	}
	var snapshots [2]struct {
		selection, export, preview string
	}
	for i, session := range []*nativeSession{archived, goSaved} {
		stage := [...]string{"ts-archive", "go-archive"}[i]
		tree := getNode(session, owner)
		selection := runMutation(t, session, "get_selection", `{"depth":2}`)
		flow := tree["children"].([]any)[0].(map[string]any)
		shape := flow["children"].([]any)[1].(map[string]any)
		if shape["id"] != rect || shape["y"] != float64(203) || !reflect.DeepEqual(selection["selection"], []any{tree}) {
			t.Fatalf("%s 的树和选区不一致: %+v / %+v", stage, shape, selection)
		}
		jsx := runMutation(t, session, "get_jsx", fmt.Sprintf(`{"id":%q}`, rect))["jsx"].(string)
		if !strings.Contains(jsx, `y={203}`) {
			t.Fatalf("%s 的矩形 JSX: %s", stage, jsx)
		}
		png := nativeCall(t, session, Command{Action: "tool", Name: "export_image",
			Args: jsontext.Value(fmt.Sprintf(`{"ids":[%q,%q],"scale":1}`, label, rect))})
		im := decodeOccurrenceExport(t, png, "PNG")
		if im.Bounds().Dx() != 85 || im.Bounds().Dy() != 215 {
			t.Fatalf("%s 的相对导出边界: %v", stage, im.Bounds())
		}
		r, g, b, a := im.At(8, 207).RGBA()
		if r != 0x4444 || g != 0x8888 || b != 0xaaaa || a != 0xffff {
			t.Fatalf("%s 缺少移位后的矩形像素: %x %x %x %x", stage, r, g, b, a)
		}
		preview := nativeCall(t, session, Command{Action: "preview"})
		for name, value := range map[string]string{"relative.png": png.Image.Base64, "page.png": preview.Image.Base64} {
			data, err := base64.StdEncoding.DecodeString(value)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(t.ArtifactDir(), stage+"-"+name), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		data, err := json.Marshal(map[string]any{"tree": tree, "selection": selection, "rectangleJSX": jsx}, json.Deterministic(true))
		if err != nil {
			t.Fatal(err)
		}
		snapshots[i].selection, snapshots[i].export, snapshots[i].preview = string(data), png.Image.Base64, preview.Image.Base64
		if err := os.WriteFile(filepath.Join(t.ArtifactDir(), stage+".json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if snapshots[0] != snapshots[1] {
		t.Fatal("TS 和 Go 归档的读取结果、相对导出或页面预览不同")
	}
	after, err := os.ReadFile(input)
	if err != nil || !bytes.Equal(before, after) || !bytes.Equal(before, writeMutationFIG(t, archived)) || archived.revision != 0 {
		t.Fatalf("直接打开和读取后，原文件、原始写回或修订号发生变化: %v", err)
	}
}
