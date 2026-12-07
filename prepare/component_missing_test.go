package prepare

import (
	"bytes"
	"os"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func openMissingComponentFixture(t *testing.T, path string) *figcodec.Document {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	doc, err := figcodec.OpenDocument(ctx, archive)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestCheckCompatibilityForDanglingInstance(t *testing.T) {
	doc := openMissingComponentFixture(t, "testdata/instance-physical-mixed.fig")
	ctx := t.Context()
	for _, local := range []uint32{10, 12} {
		id := figcodec.ID{Session: 1742024462, Local: local}
		if err := CheckCompatibilityFor(ctx, doc, id); err != nil {
			t.Fatalf("选中的缺主组件实例 %s 无法进入原生会话: %v", id, err)
		}
		scene, err := projectScopedScene(ctx, doc, nil, true, false, nil, id)
		if err != nil {
			t.Fatal(err)
		}
		layer := scene.nodes[id]
		children, err := preparedChildIDs(layer)
		if err != nil || len(children) != 0 || layer["type"] != "INSTANCE" || layer["componentId"] != "404:909" {
			t.Fatalf("实例 %s 的场景子层或源引用不符: %v / %v", id, layer, err)
		}
	}
}

func TestNestedSwapsRememberEachOwnersDeclaredComponent(t *testing.T) {
	doc := openMissingComponentFixture(t, "testdata/nested-missing-components.fig")
	scene, err := project(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	// The released converter keeps the inner owner's choice even when its placement
	// displays an outer owner's choice. A swap on the outer owner alone adds no self claim.
	for _, tc := range []struct{ owner, active, declared string }{
		{"4:102", "4:77", ""}, {"4:105", "4:3", ""},
		{"4:108", "4:8", ""}, {"4:111", "4:77", ""},
		{"4:114", "4:8", "4:8"}, {"4:117", "4:77", "4:77"},
		{"4:120", "4:8", "4:3"}, {"4:123", "4:78", "4:8"}, {"4:126", "4:78", ""},
	} {
		children, err := preparedChildIDs(preparedLayer(t, scene, tc.owner))
		if err != nil || len(children) != 1 {
			t.Fatalf("%s 嵌套放置不符: %v / %v", tc.owner, children, err)
		}
		layer := scene.nodes[children[0]]
		claims := layer["instanceOverrides"].(map[string]any)["self"].(map[string]any)["entries"].([]preparedEntry)
		var declared any
		for _, field := range claims {
			if field[0] == "componentId" {
				declared = field[1]
			}
		}
		if layer["componentId"] != tc.active || tc.declared == "" && declared != nil || tc.declared != "" && declared != tc.declared {
			t.Errorf("%s 的有效组件和声明值 = %v / %v，期望 %s / %q", tc.owner, layer["componentId"], declared, tc.active, tc.declared)
		}
	}
}

func TestDanglingSourceMaskAndDiagnosticOwnership(t *testing.T) {
	for _, tc := range []struct {
		fixture     string
		diagnostics int64
	}{
		{"dangling-layout-mask", 1},
		{"dangling-retired-path", 2},
		{"dangling-replaced-roots", 0},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			doc := openMissingComponentFixture(t, "testdata/"+tc.fixture+".fig")
			scene, err := project(t.Context(), doc)
			if err != nil {
				t.Fatal(err)
			}
			if scene.diagnostics != tc.diagnostics {
				t.Fatalf("诊断数 %d，期望 %d", scene.diagnostics, tc.diagnostics)
			}
			if tc.fixture == "dangling-layout-mask" {
				mask := preparedLayer(t, scene, "1:7")
				if mask["isMask"] != true || mask["maskType"] != "VECTOR" || mask["layoutMode"] != "HORIZONTAL" {
					t.Fatalf("失去主组件后应应用源记录的蒙版和布局")
				}
				self := mask["instanceOverrides"].(map[string]any)["self"].(map[string]any)["entries"].([]preparedEntry)
				if len(self) != 0 {
					t.Fatalf("独立源记录不应生成实例覆盖表: %v", self)
				}
			}
		})
	}
}
