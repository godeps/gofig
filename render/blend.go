package render

// BlendMode 标记一次绘制使用的 FIG 合成模式，零值使用普通源覆盖。
type BlendMode uint8

// 顺序对应原生桥接协议，线性加深和减淡使用各自的着色器。
var blendNames = [...]string{
	"NORMAL", "DARKEN", "MULTIPLY", "COLOR_BURN", "LIGHTEN", "SCREEN", "COLOR_DODGE", "OVERLAY",
	"SOFT_LIGHT", "HARD_LIGHT", "DIFFERENCE", "EXCLUSION", "HUE", "SATURATION", "COLOR", "LUMINOSITY",
	"LINEAR_BURN", "LINEAR_DODGE",
}

// ParseBlendMode 仅接受原生画布已实现的 FIG 合成模式。
func ParseBlendMode(name string) (BlendMode, bool) {
	if name == "" || name == "NORMAL" || name == "PASS_THROUGH" {
		return 0, true
	}
	for i, mode := range blendNames[1:] {
		if mode == name {
			return BlendMode(i + 1), true
		}
	}
	return 0, false
}
