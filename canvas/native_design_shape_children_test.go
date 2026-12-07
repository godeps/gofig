package canvas

import (
	"encoding/json/v2"
	"fmt"
	"strings"
	"testing"
)

func TestStaticJSXShapeChildrenRoundTrip(t *testing.T) {
	for _, item := range []struct{ tag, props string }{{"Rectangle", ""}, {"Ellipse", ""}, {"Line", ""}, {"Star", ""}, {"Polygon", ""}, {"Vector", ` d="M0 0 L20 10 L0 20 Z"`}} {
		t.Run(item.tag, func(t *testing.T) {
			s := newDesignTestSession(t, Native{})
			root := renderDesignTest(t, s, fmt.Sprintf(`<%[1]s name="Host"%[2]s>Ignored literal<Rectangle name="Inside" x={3} y={4} w={19} h={11} fill="#17324a"/>tail</%[1]s>`, item.tag, item.props))[0]
			n, _ := s.doc.Node(root)
			if len(n.Children) != 1 {
				t.Fatalf("children %v", n.Children)
			}
			leaf := renderDesignTest(t, s, `<Rectangle name="Move" x={7} y={12} w={8} h={5}/>`)[0]
			args, err := json.Marshal(map[string]string{"id": leaf.String(), "parent_id": root.String()})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.modifyLayer("reparent_node", args); err != nil {
				t.Fatal(err)
			}
			renderInlineTest(t, s, map[string]string{"jsx": `<Ellipse name="Added" w={12} h={6}/>`, "parent_id": root.String()})
			s.doc, s.layout = reopenDesignTest(t, s.doc), nil
			n, _ = s.doc.Node(root)
			if len(n.Children) != 3 {
				t.Fatal(n.Children)
			}
			for i, name := range []string{"Inside", "Move", "Added"} {
				child, _ := s.doc.Node(n.Children[i])
				if child.Name != name || child.Parent != root {
					t.Fatal(child.Name, child.Parent)
				}
			}
			jsx := readNativeJSXTest(t, s, root.String()).JSX
			if !strings.Contains(jsx, `name="Move"`) || !strings.Contains(jsx, `name="Inside"`) || !strings.Contains(jsx, `name="Added"`) || strings.Contains(jsx, "Ignored literal") {
				t.Fatal(jsx)
			}
			copyID := renderDesignTest(t, s, jsx)[0]
			copy, _ := s.doc.Node(copyID)
			if len(copy.Children) != 3 {
				t.Fatal(copy.Children)
			}
		})
	}
}
func TestStaticTextLayerChildUsesIndependentToolIdentity(t *testing.T) {
	s := newDesignTestSession(t, Native{})
	host := renderDesignTest(t, s, `<Text name="Label" w={50} h={20} textAutoResize="none">Editable</Text>`)[0]
	renderInlineTest(t, s, map[string]string{"jsx": `<Rectangle name="Independent" x={4} y={6} w={13} h={7}/>`, "parent_id": host.String()})
	s.doc, s.layout = reopenDesignTest(t, s.doc), nil
	n, _ := s.doc.Node(host)
	if len(n.Children) != 1 {
		t.Fatal(n.Children)
	}
	jsx := readNativeJSXTest(t, s, host.String()).JSX
	if !strings.Contains(jsx, "Editable") || strings.Contains(jsx, "Independent") {
		t.Fatal(jsx)
	}
	child := readNativeJSXTest(t, s, n.Children[0].String()).JSX
	if !strings.Contains(child, "Independent") {
		t.Fatal(child)
	}
}
