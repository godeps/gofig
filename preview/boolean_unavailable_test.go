//go:build !gofig_native || !cgo

package preview

import (
	"bytes"
	"context"
	"errors"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func TestEditedBooleanRejectsStaleOutlineWithoutNative(t *testing.T) {
	ctx := context.Background()
	doc := loadMaterialBooleans(t)
	id, _ := figcodec.ParseID("50731:11314")
	operand, _ := figcodec.ParseID("50731:11316")
	original, err := doc.Geometry(ctx, id, false)
	if err != nil || len(original) != 1 {
		t.Fatalf("原存轮廓读取失败: %v", err)
	}
	if err := doc.SetSolidFill(ctx, operand, figcodec.Color{R: 1, A: 1}); err != nil {
		t.Fatal(err)
	}
	recolored, err := doc.Geometry(ctx, id, false)
	if err != nil || len(recolored) != 1 || !bytes.Equal(recolored[0].Commands, original[0].Commands) {
		t.Fatalf("换色后可安全保留的轮廓读取失败: %v", err)
	}
	if err := doc.SetGeometry(ctx, operand, figcodec.GeometryChange{X: new(float32(9))}); err != nil {
		t.Fatal(err)
	}
	if _, err := Frame(ctx, doc, id, materialBooleanViewport(t, doc, id)); !errors.Is(err, figrender.ErrUnavailable) {
		t.Fatalf("移动操作数后应报告缺少原生重算能力: %v", err)
	}
	var output bytes.Buffer
	if err := doc.Write(ctx, &output); !errors.Is(err, figrender.ErrUnavailable) || output.Len() != 0 {
		t.Fatalf("移动操作数后无法原生重算时不能写出陈旧归档: len=%d err=%v", output.Len(), err)
	}
}
