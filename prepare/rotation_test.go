package prepare

import (
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

// 数值取自编辑器读取对应原始记录后产生的场景坐标。
func TestNuxtPhysicalPlacementMatchesEditorRotationAndPivot(t *testing.T) {
	checkPhysicalPlacement(t, "nuxtui.fig", []placementCase{
		{figcodec.ID{Session: 3729, Local: 2877}, 90, 882.5, 4849.5},
		{figcodec.ID{Session: 170, Local: 29075}, 0.3653241069599258, -2.116617537955778, -1.9094075370843935},
		{figcodec.ID{Session: 1815, Local: 29310}, -45, 2.4852811358199913, 6.000000000000001},
	})
}

func TestMaterialPhysicalPlacementMatchesEditorRotationAndPivot(t *testing.T) {
	checkPhysicalPlacement(t, "material3.fig", []placementCase{
		{figcodec.ID{Session: 58005, Local: 8540}, -59.99999955470795, 14.675623199756021, -8.405696679257161},
		{figcodec.ID{Session: 58005, Local: 8546}, -65.00000028881458, 14.047665143284991, -6.37207340354891},
	})
}

type placementCase struct {
	id            figcodec.ID
	degrees, x, y float64
}

func checkPhysicalPlacement(t *testing.T, fixture string, cases []placementCase) {
	t.Helper()
	d := openSceneFixture(t, fixture)
	for _, tc := range cases {
		n, ok := d.Node(tc.id)
		if !ok {
			t.Fatalf("缺少图层 %s", tc.id)
		}
		layer := map[string]any{}
		if err := projectPlacement(layer, n); err != nil {
			t.Fatal(err)
		}
		if layer["rotation"] != tc.degrees || layer["x"] != tc.x || layer["y"] != tc.y {
			t.Errorf("图层 %s 的旋转或枢轴位置不符: %v", tc.id, layer)
		}
	}
}
