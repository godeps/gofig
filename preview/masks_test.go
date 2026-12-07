package preview

import (
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func TestMaskDrawBudgetIncludesComposition(t *testing.T) {
	b := frameBuilder{frame: figrender.Frame{Draws: make([]figrender.Draw, maxFrameDraws-10)}}
	var siblings paintMasks
	mask := figcodec.Node{Visible: true, IsMask: true, MaskType: "LUMINANCE"}
	if err := siblings.paint(&b, mask, func() error {
		b.frame.Draws = append(b.frame.Draws, figrender.Draw{Op: figrender.Rectangle})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := siblings.paint(&b, figcodec.Node{Visible: true}, func() error {
		if b.checkDrawLimit(1) == nil {
			t.Fatal("绘制预算遗漏待写入的蒙版指令")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	siblings.finish(&b)
	if b.maskDraws != 0 || len(b.frame.Draws) != maxFrameDraws {
		t.Fatalf("蒙版预算与合成结果不一致: %d 待写入，%d 已写入", b.maskDraws, len(b.frame.Draws))
	}
}
