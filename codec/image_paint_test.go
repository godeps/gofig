package codec

import (
	"maps"
	"strings"
	"testing"
)

func TestImagePaintKeepsSourceReferenceAndCropDistinct(t *testing.T) {
	doc, err := NewDocument(t.Context(), "图片颜料")
	if err != nil {
		t.Fatal(err)
	}
	base := map[string]any{
		"type": "IMAGE", "image": map[string]any{"hash": []byte{1}, "name": "原图"},
		"imageThumbnail": map[string]any{"hash": []byte{2}}, "imageShouldColorManage": false,
		"transform": encodeMatrix([6]float32{.5, 0, .2, 0, .7, .1}),
	}
	for _, test := range []struct {
		name    string
		patch   map[string]any
		mode    string
		wantErr string
	}{
		{name: "默认填充", mode: "FILL"},
		{name: "适应", patch: map[string]any{"imageScaleMode": "FIT"}, mode: "FIT"},
		{name: "平铺", patch: map[string]any{"imageScaleMode": "TILE", "scale": float32(.5)}, mode: "TILE"},
		{name: "裁切", patch: map[string]any{"imageScaleMode": "STRETCH"}, mode: "CROP"},
		{name: "只有缩略图", patch: map[string]any{"image": nil}, wantErr: "image.hash"},
		{name: "内嵌数据引用", patch: map[string]any{"image": map[string]any{"hash": []byte{1}, "dataBlob": uint32(0)}}, wantErr: "image.dataBlob"},
		{name: "显式色彩管理", patch: map[string]any{"imageShouldColorManage": true}, mode: "FILL"},
		{name: "动画", patch: map[string]any{"animatedImage": map[string]any{"hash": []byte{3}}}, wantErr: "animatedImage"},
		{name: "奇异裁切", patch: map[string]any{"imageScaleMode": "STRETCH", "transform": encodeMatrix([6]float32{})}, wantErr: "裁切变换"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fields := maps.Clone(base)
			for name, value := range test.patch {
				if value == nil {
					delete(fields, name)
				} else {
					fields[name] = value
				}
			}
			paints, err := doc.DecodePaintPayload(t.Context(), []any{fields})
			if err != nil || len(paints) != 1 {
				t.Fatalf("解码图片颜料: %v / %v", paints, err)
			}
			paint := paints[0]
			err = CheckImagePaint(paint)
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("期望图片诊断 %q，实际 %v", test.wantErr, err)
				}
				return
			}
			managed, _ := fields["imageShouldColorManage"].(bool)
			if err != nil || paint.ImageColorManaged != managed || paint.ImageHash != "01" || paint.ImageMode != test.mode ||
				(paint.ImageTransform != nil) != (test.mode == "CROP") {
				t.Fatalf("原图引用或取样模式不符: %+v / %v", paint, err)
			}
			if paint.ImageTransform != nil && *paint.ImageTransform != ([6]float32{.5, 0, .2, 0, .7, .1}) {
				t.Fatalf("裁切矩阵改变: %v", *paint.ImageTransform)
			}
		})
	}
	base["imageScaleMode"] = "FILL"
	field := doc.node.Field("fillPaints").RecordArrayElement()
	raw, err := field.Build(t.Context(), base)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = field.Rewrite(t.Context(), raw, map[string][]byte{"imageScaleMode": {99}, "blendMode": {99}})
	if err != nil {
		t.Fatal(err)
	}
	paint, err := readPaint(t.Context(), field, raw)
	if err != nil || paint.ImageMode != "#99" || paint.BlendMode != "#99" || CheckImagePaint(paint) == nil {
		t.Fatalf("未知枚举不得回退为普通填充或普通混合: %+v / %v", paint, err)
	}
}
