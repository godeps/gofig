package prepare

import (
	"reflect"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestRealStrokeProjection(t *testing.T) {
	cases := []struct {
		name, fixture, id string
		cap, join, align  string
		dash              []any
		binding           string
		rgb               [3]byte
	}{
		{"Gold", "gold-preview.fig", "1:72", "ROUND", "ROUND", "CENTER", []any{}, "", [3]byte{}},
		{"Material3", "material3.fig", "50716:11372", "NONE", "MITER", "INSIDE", []any{float32(0), float32(0)}, "54778:431", [3]byte{202, 196, 208}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			doc := openSceneFixture(t, tc.fixture)
			scene, err := newSceneProjection(ctx, doc)
			if err != nil {
				t.Fatal(err)
			}
			id, err := figcodec.ParseID(tc.id)
			if err != nil {
				t.Fatal(err)
			}
			node, found := doc.Node(id)
			if !found {
				t.Fatal("缺少原稿图层")
			}
			layer, err := scene.projectNode(ctx, node, false)
			if err != nil || scene.nativeBlock != "" {
				t.Fatalf("原稿描边仍无法投影: %q / %v", scene.nativeBlock, err)
			}
			strokes, _ := layer["strokes"].([]map[string]any)
			color := projectPaintColor(figcodec.Color{R: float32(tc.rgb[0]) / 255, G: float32(tc.rgb[1]) / 255, B: float32(tc.rgb[2]) / 255, A: 1})
			if len(strokes) != 1 || strokes[0]["cap"] != tc.cap || strokes[0]["join"] != tc.join ||
				strokes[0]["align"] != tc.align || strokes[0]["weight"] != float64(1) ||
				!reflect.DeepEqual(strokes[0]["dashPattern"], tc.dash) || !reflect.DeepEqual(strokes[0]["color"], color) {
				t.Fatalf("投影描边属性不符: %+v", strokes)
			}
			paths, _ := layer["strokeGeometry"].([]map[string]any)
			source, err := doc.Geometry(ctx, id, true)
			if err != nil || len(paths) != 1 || !reflect.DeepEqual(paths, projectGeometry(source)) {
				t.Fatalf("投影未保留源描边轮廓: 路径数 %d / %v", len(paths), err)
			}
			bindings, _ := layer["boundVariables"].(map[string]string)
			if bindings["strokes/0/color"] != tc.binding {
				t.Fatalf("投影未保留源颜色变量: %+v", bindings)
			}
		})
	}
}

func TestRealPlacedCornerProjection(t *testing.T) {
	for _, sample := range []struct {
		file  string
		kinds map[string]string
	}{
		{"gold-preview.fig", map[string]string{"1:193": "INSTANCE"}},
		{"material3.fig", map[string]string{"50723:10929": "COMPONENT_SET", "55870:2704": "SECTION", "55879:3581": "SECTION", "55412:15783": "SECTION"}},
	} {
		t.Run(sample.file, func(t *testing.T) {
			ctx := t.Context()
			doc := openSceneFixture(t, sample.file)
			scene, err := newSceneProjection(ctx, doc)
			if err != nil {
				t.Fatal(err)
			}
			for ref, want := range sample.kinds {
				t.Run(ref, func(t *testing.T) {
					id, err := figcodec.ParseID(ref)
					if err != nil {
						t.Fatal(err)
					}
					node, ok := doc.Node(id)
					if !ok {
						t.Fatal("原稿缺少目标")
					}
					layer, err := scene.projectNode(ctx, node, node.Kind == "INSTANCE")
					if err != nil || scene.nativeBlock != "" || layer["type"] != want || layer["independentCorners"] != true {
						t.Fatalf("原稿容器的圆角投影错误：%v, %v, %q, %v", layer["type"], layer["independentCorners"], scene.nativeBlock, err)
					}
				})
			}
		})
	}
}
