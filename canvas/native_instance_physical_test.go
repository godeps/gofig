//go:build gofig_native && cgo

package canvas

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	figrender "github.com/godeps/gofig/render"
)

func TestPublishedInstancePhysicalRecordsRoundTrip(t *testing.T) {
	const (
		prefix         = "1742024462:"
		known          = prefix + "6"
		knownControl   = prefix + "8"
		missing        = prefix + "10"
		missingControl = prefix + "12"
		pink           = prefix + "14"
		green          = prefix + "15"
		renamed        = "Reviewed instance"
	)
	release, manifest := os.Getenv("GOFIG_TEST_TS_WORKER"), os.Getenv("GOFIG_TEST_FONT_MANIFEST")
	if release == "" || manifest == "" {
		t.Skip("设置 GOFIG_TEST_TS_WORKER 和 GOFIG_TEST_FONT_MANIFEST 运行发布版往返")
	}
	fonts, font, err := figrender.LoadFontManifest(manifest, "Inter")
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := figrender.NewRenderer(fonts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	native, _, _, _ := startCanvasFixture(t, Native{Renderer: renderer, Font: font}, 2)
	reference, _, _, _ := startCanvasFixture(t, Local{Executable: release}, 2)
	parity := jamParentParity{evidence: os.Getenv("GOFIG_TEST_INSTANCE_PHYSICAL_ARTIFACTS")}
	fixture := func(name string) string {
		return filepath.Join("..", "prepare", "testdata", "instance-physical-"+name+".fig")
	}
	checkInstance := func(t *testing.T, s Session, id, name string, master bool) {
		t.Helper()
		n := jamParentNode(t, s, id)
		if n.Kind != "INSTANCE" || n.Name != name || master && (len(n.Children) != 1 || n.Children[0].Name != "Blue template" ||
			n.Children[0].X != 11 || n.Children[0].Y != 13) || !master && len(n.Children) != 0 {
			t.Fatalf("实例 %s 的可见内容不符: %+v", id, n)
		}
		_, jsx := jamParentTool(t, s, "get_jsx", map[string]any{"id": id})
		if !strings.Contains(jsx["jsx"], name) || strings.Contains(jsx["jsx"], "physical") ||
			!master && strings.Contains(jsx["jsx"], "Blue template") {
			t.Fatalf("实例 JSX 未保留正确的可见内容: %s", jsx["jsx"])
		}
		t.Logf("%s %s: %s", n.ID, n.Kind, jsx["jsx"])
	}
	checkHidden := func(t *testing.T, s Session, id string) {
		t.Helper()
		jamParentReject(t, s, "get_node", map[string]any{"id": id})
		jamParentReject(t, s, "get_jsx", map[string]any{"id": id})
		jamParentReject(t, s, "export_image", map[string]any{"ids": []string{id}, "format": "PNG"})
		jamParentReject(t, s, "update_node", map[string]any{"id": id, "name": "unauthorized"})
	}
	checkSelection := func(t *testing.T, s Session, id, name string, childCount int) {
		t.Helper()
		reply, _ := jamParentTool(t, s, "get_selection", map[string]any{"depth": 2})
		var selected struct {
			Layers []nativeNodeInfo `json:"selection"`
		}
		if err := json.Unmarshal([]byte(reply.Text), &selected); err != nil || len(selected.Layers) != 1 {
			t.Fatalf("选区应只有一个图层: %s / %v", reply.Text, err)
		}
		layer := selected.Layers[0]
		if layer.ID != id || layer.Name != name || len(layer.Children) != childCount {
			t.Fatalf("选区图层应使用可见实例内容: %+v", layer)
		}
	}

	for _, tc := range []struct {
		name, source, selected, originalName, hidden, hiddenName, sibling string
		hasMaster                                                         bool
	}{
		{"known", "known", known, "Known with raw", pink, "Pink physical", knownControl, true},
		{"isolated missing master", "mixed", missing, "Missing with raw", green, "Green physical", missingControl, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := fixture(tc.source)
			before := jamParentRecords(t, jamParentReadFIG(t, source))
			childCount := 0
			if tc.hasMaster {
				childCount = 1
			}
			workers := []struct {
				name string
				api  Backend
			}{{"go", native}, {"ts", reference}}
			for _, writer := range workers {
				s, dir := parity.open(t, writer.api, writer.name+"-write", source, tc.selected)
				checkInstance(t, s, tc.selected, tc.originalName, tc.hasMaster)
				checkSelection(t, s, tc.selected, tc.originalName, childCount)
				checkHidden(t, s, tc.hidden)
				jamParentReject(t, s, "update_node", map[string]any{"id": tc.sibling, "name": "outside selection"})
				reply, _ := jamParentTool(t, s, "find_nodes", map[string]any{"name": tc.hiddenName})
				var found struct {
					Count int `json:"count"`
				}
				if err := json.Unmarshal([]byte(reply.Text), &found); err != nil || found.Count != 0 {
					t.Fatalf("搜索不应列出隐藏记录: %s / %v", reply.Text, err)
				}
				jamParentShot(t, s, tc.selected, dir, "before")
				jamParentTool(t, s, "update_node", map[string]any{"id": tc.selected, "name": renamed})
				path := jamParentSave(t, s, dir)
				s.Close()
				reopened := jamParentRecords(t, jamParentReadFIG(t, path))
				if len(before) != len(reopened) {
					t.Fatalf("%s 修改名称后的源记录数: %d / %d", writer.name, len(before), len(reopened))
				}
				jamParentAssertRecords(t, before, reopened, tc.selected)
				for _, reader := range workers {
					cold, coldDir := parity.open(t, reader.api, writer.name+"-read-"+reader.name, path, tc.selected)
					checkInstance(t, cold, tc.selected, renamed, tc.hasMaster)
					checkSelection(t, cold, tc.selected, renamed, childCount)
					checkHidden(t, cold, tc.hidden)
					jamParentShot(t, cold, tc.selected, coldDir, "reopened")
					cold.Close()
				}
			}
			s, _, err := native.Open(t.Context(), Spec{InputPath: source, OutputDir: t.TempDir(), RunID: "hidden-selection", MaxSteps: 5, SelectionIDs: []string{tc.hidden}})
			if err == nil {
				s.Close()
				t.Fatal("原生会话不应接收隐藏的源子层作为选区")
			}
		})
	}
}
