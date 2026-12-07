package render

import (
	"strings"
	"testing"
)

func TestBackdropBlurUsesTransientLayerBudget(t *testing.T) {
	ctx := t.Context()
	blur := Draw{Op: BackdropBlur, Width: 208, Height: 428, Transform: [6]float32{1, 0, 0, 0, 1, 0},
		Effect: &Effect{Mode: EffectBlur, Sigma: 1.72}}
	frame := Frame{Width: 4096, Height: 4096, Draws: []Draw{blur, blur}}
	if err := frame.validate(ctx); err != nil {
		t.Fatalf("连续背景模糊应各自释放缓冲: %v", err)
	}
	frame.Draws = []Draw{{Op: BeginOpacityGroup}, blur, {Op: EndGroup}}
	if err := frame.validate(ctx); err == nil || !strings.Contains(err.Error(), "缓冲超限") {
		t.Fatalf("背景模糊绕过外层合成缓冲限制: %v", err)
	}
	frame.Draws = []Draw{blur, {Op: EndGroup}}
	if err := frame.validate(ctx); err == nil || !strings.Contains(err.Error(), "分组不匹配") {
		t.Fatalf("背景模糊遗留可供关闭的分组: %v", err)
	}
}
