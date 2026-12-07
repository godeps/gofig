package codec

import "testing"

func TestNodeSceneKindMatchesTypeScriptImporter(t *testing.T) {
	tests := []struct {
		name           string
		node           Node
		want           string
		nativeFallback bool
	}{
		{name: "普通矩形", node: Node{Kind: "RECTANGLE"}, want: "RECTANGLE"},
		{name: "旧组件", node: Node{Kind: "SYMBOL"}, want: "COMPONENT"},
		{name: "规则多边形", node: Node{Kind: "REGULAR_POLYGON"}, want: "POLYGON"},
		{name: "路径文字", node: Node{Kind: "TEXT_PATH"}, want: "TEXT"},
		{name: "组件集", node: Node{Kind: "FRAME", ComponentSet: true}, want: "COMPONENT_SET"},
		{
			name: "wire 分组",
			node: Node{Kind: "FRAME", ResizeToFit: true, Stack: StackLayout{Direction: "NONE"}},
			want: "GROUP",
		},
		{name: "代码块降级", node: Node{Kind: "CODE_BLOCK"}, want: "RECTANGLE", nativeFallback: true},
		{name: "切片降级", node: Node{Kind: "SLICE"}, want: "RECTANGLE", nativeFallback: true},
		{name: "无网络画笔降级", node: Node{Kind: "BRUSH"}, want: "RECTANGLE", nativeFallback: true},
		{
			name: "有网络画笔",
			node: Node{Kind: "BRUSH", HasVectorData: true},
			want: "VECTOR",

			nativeFallback: true,
		},
		{name: "未映射的 wire 类型", node: Node{Kind: "WIDGET"}, want: "RECTANGLE", nativeFallback: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := test.node.SceneKind(); got != test.want {
				t.Fatalf("SceneKind() = %q，期望 %q", got, test.want)
			}
			fallback, ok := test.node.NativeFallbackKind()
			if ok != test.nativeFallback || ok && fallback != test.want {
				t.Fatalf("NativeFallbackKind() = %q, %v，期望 %q, %v", fallback, ok, test.want, test.nativeFallback)
			}
		})
	}
}
