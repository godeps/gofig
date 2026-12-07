package codec

import "math"

// ScenePlacement 将归档原点和完整变换投影为编辑器的坐标、旋转及水平翻转。
// 缩放与约束处理过的实例可传入高精度的最终原点和尺寸。
func ScenePlacement(kind string, m [6]float32, origin, size [2]float64) (float64, float64, float64, bool) {
	if kind == "DOCUMENT" || m[0] == 1 && m[1] == 0 && m[3] == 0 && m[4] == 1 {
		return origin[0], origin[1], 0, false
	}
	rotation, flip := sceneOrientation(m)
	px, py := size[0]/2, size[1]/2
	if kind == "LINE" {
		px, py = 0, 0
	}
	// 场景使用旋转和翻转；源记录继续保存完整的仿射矩阵供 FIG 写回。
	radians := rotation * math.Pi / 180
	sin, cos := figTransformSinCos(radians)
	placedX, placedY := sin*py+(1-cos)*px, -sin*px+(1-cos)*py
	if flip {
		placedX = size[0] - placedX
	}
	return origin[0] - placedX, origin[1] - placedY, rotation, flip
}

// SceneAffineTransform projects an archived non-rigid layer into the transform
// actually drawn by the scene. A position, turn and optional horizontal
// reflection describe that scene. The complete wire matrix stays on the node.
func (n Node) SceneAffineTransform() ([6]float32, bool) {
	m := n.Transform
	if m[0] == 1 && m[1] == 0 && m[3] == 0 && m[4] == 1 {
		return m, false
	}
	switch n.Kind {
	case "RECTANGLE", "TEXT", "VECTOR", "GROUP", "INSTANCE":
	default:
		return m, false
	}
	if n.IsMask || n.Stack.Direction != "" && n.Stack.Direction != "NONE" {
		return m, false
	}
	a, b, c, d := float64(m[0]), float64(m[1]), float64(m[3]), float64(m[4])
	det := a*d - b*c
	if math.Abs(det) <= 1e-6 || !finite(m[2]) || !finite(m[5]) || math.IsInf(det, 0) || math.IsNaN(det) {
		return m, false
	}
	if math.Abs(a*a+c*c-1) <= 1e-5 && math.Abs(b*b+d*d-1) <= 1e-5 && math.Abs(a*b+c*d) <= 1e-5 {
		return m, false
	}
	rotation, flip := sceneOrientation(m)
	sin, cos := figTransformSinCos(rotation * math.Pi / 180)
	m[0], m[1], m[3], m[4] = float32(cos), -float32(sin), float32(sin), float32(cos)
	if flip {
		m[0], m[1] = -m[0], -m[1]
	}
	return m, true
}

// A reflected layer takes its angle from the second row of the FIG matrix.
func sceneOrientation(m [6]float32) (rotation float64, flip bool) {
	a, b, c, d := float64(m[0]), float64(m[1]), float64(m[3]), float64(m[4])
	flip = a*d-b*c < 0
	if flip {
		a = d
	}
	return figTransformAngle(c, a) * (180 / math.Pi), flip
}

// π 的双精度高位 math.Pi 之后的余量，用于约化直角附近的参数。
const piLow = 1.2246467991473532072e-16

// figTransformAngle 从 FIG 的仿射矩阵恢复场景角度。以最近的参考角缩小反正切的
// 输入，并在还原象限时保留参考角的低位，与 JS 读取器在直角附近的舍入一致。
func figTransformAngle(y, x float64) float64 {
	if x == 0 || y == 0 {
		return math.Atan2(y, x)
	}
	// π 和 atan(1/2)、atan(3/2) 的高低位拆分。
	const halfHigh, halfLow = 0.463647609000806093515, 2.26987774529616870924e-17
	const threeHalvesHigh, threeHalvesLow = 0.982793723247329054082, 1.39033110312309984516e-17
	slope := math.Abs(y / x)
	var angle float64
	switch {
	case slope >= 2.4375:
		angle = math.Pi/2 - (math.Atan(1/slope) - piLow/2)
	case slope >= 1.1875:
		angle = threeHalvesHigh + (math.Atan((slope-1.5)/(1+1.5*slope)) + threeHalvesLow)
	case slope >= 0.6875:
		angle = math.Pi/4 + (math.Atan((slope-1)/(slope+1)) + piLow/4)
	case slope >= 0.4375:
		angle = halfHigh + (math.Atan((2*slope-1)/(2+slope)) + halfLow)
	default:
		angle = math.Atan(slope)
	}
	if x < 0 {
		angle = math.Pi - (angle - piLow)
	}
	return math.Copysign(angle, y)
}

// figTransformSinCos 保留编辑器旋转枢轴计算所用的双精度结果。
func figTransformSinCos(radians float64) (sin, cos float64) {
	sin, cos = math.Sincos(radians)
	switch a := math.Abs(radians); {
	case a < math.Pi/4:
		half := math.Sin(radians / 2)
		cos = 1 - 2*half*half
	case a > math.Pi/4 && a < 3*math.Pi/4:
		// 用高低两部分约化 π/2，以保留接近直角时的低位。
		const high, low = 1.57079632673412561417, 6.07710050650619224932e-11
		z := a - high
		reduced := z - low
		sin = math.Copysign(figReducedCos(reduced, (z-reduced)-low), radians)
	}
	return sin, cos
}

// Cosine kernel adapted from fdlibm.
// Copyright (C) 1993 by Sun Microsystems, Inc. All rights reserved.
// Developed at SunPro, a Sun Microsystems, Inc. business.
// Permission to use, copy, modify, and distribute this software is freely
// granted, provided that this notice is preserved.
func figReducedCos(x, tail float64) float64 {
	const c1, c2 = 4.16666666666666019037e-02, -1.38888888888741095749e-03
	const c3, c4 = 2.48015872894767294178e-05, -2.75573143513906633035e-07
	const c5, c6 = 2.08757232129817482790e-09, -1.13596475577881948265e-11
	z := x * x
	z2 := z * z
	r := z*(c1+z*(c2+z*c3)) + z2*z2*(c4+z*(c5+z*c6))
	half := z / 2
	head := 1 - half
	return head + (((1 - head) - half) + (z*r - x*tail))
}
