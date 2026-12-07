package codec

// SceneKind 返回 FIG wire 图层在场景中的类型。未知类型与没有矢量数据的画笔遵循
// TypeScript 导入器的兼容行为，降级为矩形；原始 Kind 始终保留用于写回。
func (n Node) SceneKind() string {
	kind, _ := n.sceneKind()
	return kind
}

// NativeFallbackKind 返回未映射 wire 类型的公开绘制类型。字段、样式及几何仍由
// 共享的投影和原生绘制检查验证。原图层的 Kind 留给 FIG 写回。
func (n Node) NativeFallbackKind() (string, bool) {
	kind, mapped := n.sceneKind()
	return kind, !mapped && n.Kind != ""
}

func (n Node) nativeFallbackNode() Node {
	if kind, fallback := n.NativeFallbackKind(); fallback {
		n.Kind = kind
	}
	return n
}

func (n Node) sceneKind() (string, bool) {
	if n.Kind == "BRUSH" && n.HasVectorData {
		return "VECTOR", false
	}
	switch n.Kind {
	case "COMPONENT", "COMPONENT_SET", "DOCUMENT", "VARIABLE", "CANVAS", "FRAME", "RECTANGLE", "ROUNDED_RECTANGLE",
		"ELLIPSE", "TEXT", "LINE", "STAR", "VECTOR", "BOOLEAN_OPERATION", "GROUP",
		"SECTION", "INSTANCE", "CONNECTOR", "SHAPE_WITH_TEXT", "STICKY":
		if n.Kind == "FRAME" {
			switch {
			case n.ComponentSet:
				return "COMPONENT_SET", true
			case n.ResizeToFit && (n.Stack.Direction == "" || n.Stack.Direction == "NONE"):
				return "GROUP", true
			}
		}
		return n.Kind, true
	case "REGULAR_POLYGON":
		return "POLYGON", true
	case "SYMBOL":
		return "COMPONENT", true
	case "TEXT_PATH":
		return "TEXT", true
	default:
		return "RECTANGLE", false
	}
}
