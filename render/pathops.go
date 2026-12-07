package render

// PathOperation 指定按 FIG 图层顺序合并轮廓的方式。
type PathOperation uint8

const (
	// PathUnion 保留任一操作数覆盖的区域。
	PathUnion PathOperation = iota + 1
	// PathSubtract 从首个操作数依次减去后续操作数。
	PathSubtract
	// PathIntersect 保留所有操作数共同覆盖的区域。
	PathIntersect
	// PathXOR 保留被奇数个操作数覆盖的区域。
	PathXOR
)

// PathOperand 描述带局部变换的 FIG 路径、圆角矩形或椭圆。
type PathOperand struct {
	Shape   Operation
	Matrix  [6]float32
	Width   float32
	Height  float32
	Radius  float32
	Data    []byte
	EvenOdd bool
	// 操作数的可见描边先在局部坐标中构造，再随图层矩阵变换。
	StrokeWidth float32
	StrokeAlign string
	IncludeFill bool
}

// PathResult 保存合并后的命令、填充规则和左上右下四条紧包围边。
type PathResult struct {
	Data    []byte
	EvenOdd bool
	Bounds  [4]float32
}
