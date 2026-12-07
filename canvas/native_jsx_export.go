package canvas

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
)

const nativeJSXLimit = 12_000

type nativeJSXReply struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	JSX         string   `json:"jsx"`
	Truncated   bool     `json:"truncated,omitzero"`
	TotalLength int      `json:"totalLength,omitzero"`
	Warnings    []string `json:"warnings,omitempty"`
}

type nativeJSXExport struct {
	session  *nativeSession
	styles   *figcodec.StyleResolver
	out      nativeJSXWriter
	warnings []string
	grids    map[figcodec.ID]nativeJSXGrid
	root     figcodec.ID
	rootName string
	endNames map[string]figcodec.ID
}

func (s *nativeSession) exportNativeJSX(id figcodec.ID) (Reply, error) {
	node, _ := s.doc.Node(id)
	export := nativeJSXExport{session: s, styles: figcodec.NewStyleResolver(s.doc), root: id, rootName: node.Name}
	if node.Kind == "CANVAS" || node.Kind == "DOCUMENT" {
		return export.reply(id.String(), node.Name)
	}
	if err := export.node(id, figcodec.Node{}); err != nil {
		return Reply{}, err
	}
	return export.reply(id.String(), export.rootName)
}

func (e *nativeJSXExport) reply(id, name string) (Reply, error) {
	reply := nativeJSXReply{ID: id, Name: name, JSX: e.out.prefix.String(), Warnings: e.warnings}
	if e.out.length > nativeJSXLimit {
		reply.Truncated, reply.TotalLength = true, e.out.length
	}
	return marshalNativeReply(reply)
}

func (e *nativeJSXExport) warn(message string) {
	if !slices.Contains(e.warnings, message) {
		e.warnings = append(e.warnings, message)
	}
}

func (e *nativeJSXExport) node(id figcodec.ID, parent figcodec.Node) error {
	s := e.session
	if err := s.ctx.Err(); err != nil {
		return err
	}
	source, _ := s.doc.Node(id)
	node, err := s.currentLayout().Node(s.ctx, id)
	if err != nil {
		return err
	}
	if node.Kind == "INSTANCE" {
		return e.instance(node, parent)
	}
	children := func() error {
		for _, child := range node.Children {
			if _, reachable := s.readSources[child]; s.dependencyView && !reachable {
				continue
			}
			if err := e.node(child, node); err != nil {
				return err
			}
		}
		return nil
	}
	return e.element(node, source, parent, nil, children)
}

func (e *nativeJSXExport) element(
	node, source, parent figcodec.Node, placed *nativeJSXOccurrence, children func() error,
) error {
	if node.Kind == "TEXT_PATH" {
		// JSX 将路径文字投影为可读的文本及其实际外框，FIG 仍保留原始路径。
		box, err := e.session.doc.PathTextBounds(e.session.ctx, source)
		if err != nil {
			return err
		}
		sx, sy := float32(1), float32(1)
		if source.Width > 0 && source.Height > 0 {
			sx, sy = node.Width/source.Width, node.Height/source.Height
		}
		node.Kind = "TEXT"
		node.Transform[2] += box.X * sx
		node.Transform[5] += box.Y * sy
		node.Width, node.Height = box.Width*sx, box.Height*sy
	}
	// 原生记录按原类型保存，JSX 导出使用读取器可表示的图形。
	if kind, fallback := node.NativeFallbackKind(); fallback {
		node.Kind = kind
	}
	tag := nativeJSXTag(node)
	if tag == "" {
		return nil
	}
	switch tag {
	case "Sticky", "Shape", "Connector":
		if placed != nil || len(node.Children) != 0 {
			return fmt.Errorf("JSX export cannot represent a placed <%s> or one with source child layers.", tag)
		}
		return e.figJamElement(tag, node, parent)
	}
	var text nativeJSXText
	var err error
	if node.Kind == "TEXT" {
		text, err = e.readJSXText(node, placed)
		if err != nil {
			return err
		}
		node = text.node
	}
	if err := e.elementProps(tag, node, parent, placed); err != nil {
		return err
	}
	if err := e.geometry(node, source, placed); err != nil {
		return err
	}
	out := &e.out
	if node.Kind == "TEXT" {
		return e.textElement(text, placed)
	}
	if len(node.Children) == 0 && !(placed != nil && nativeJSXFrameLike(node)) {
		out.write(" />")
		return out.err
	}
	out.write(">")
	if err := children(); err != nil {
		return err
	}
	out.write("</" + tag + ">")
	return out.err
}

func (e *nativeJSXExport) elementProps(tag string, node, parent figcodec.Node, placed *nativeJSXOccurrence) error {
	e.out.write("<" + tag)
	e.out.attr("name", node.Name)
	if err := e.nodeFields(node, placed != nil); err != nil {
		return err
	}
	if err := e.layout(node, parent); err != nil {
		return err
	}
	return e.appearance(node, placed)
}

func nativeJSXTag(node figcodec.Node) string {
	if node.ComponentSet {
		return "ComponentSet"
	}
	switch node.Kind {
	case "FRAME":
		return "Frame"
	case "SECTION":
		return "Section"
	case "SYMBOL":
		return "Component"
	case "GROUP":
		return "Group"
	case "ROUNDED_RECTANGLE", "RECTANGLE":
		return "Rectangle"
	case "ELLIPSE":
		return "Ellipse"
	case "TEXT":
		return "Text"
	case "LINE":
		return "Line"
	case "STAR":
		return "Star"
	case "REGULAR_POLYGON":
		return "Polygon"
	case "VECTOR":
		return "Vector"
	case "STICKY":
		return "Sticky"
	case "SHAPE_WITH_TEXT":
		return "Shape"
	case "CONNECTOR":
		return "Connector"
	default:
		// 发布版对没有 JSX 元素的图层返回空源码。
		return ""
	}
}

func (e *nativeJSXExport) nodeFields(node figcodec.Node, occurrence bool) error {
	if !nativeJSXNormalBlend(node.BlendMode) {
		e.out.attr("blendMode", strings.ToLower(node.BlendMode))
	}
	return e.session.doc.VisitFields(e.session.ctx, node.ID, func(field *kiwi.Field, raw []byte) error {
		switch field.Name {
		case "parameterConsumptionMap", "componentPropDefs":
			if occurrence {
				return nil
			}
			value, err := field.DecodeValue(e.session.ctx, raw, 65_536)
			if err != nil {
				return err
			}
			entries, _ := value.(map[string]any)
			if len(figcodec.ComponentPropertyReferences(entries)) != 0 {
				e.warn("Component property bindings on definitions are exported as literal layer values.")
			}
			rows, _ := value.([]any)
			for _, item := range rows {
				row, _ := item.(map[string]any)
				if row["type"] != "VARIANT" && row["isDeleted"] != true {
					e.warn("JSX does not recreate custom property definitions on a copied component.")
					break
				}
			}

		}
		return nil
	})
}

func (w *nativeJSXWriter) literalAttr(name string, value any) {
	w.write(" " + name + "={")
	w.literal(value)
	w.write("}")
}

func (w *nativeJSXWriter) literal(value any) {
	if w.err != nil {
		return
	}
	data, err := json.Marshal(value, json.Deterministic(true))
	if err != nil {
		w.err = errors.New("JSX export found an invalid literal.")
		return
	}
	w.write(string(data))
}
