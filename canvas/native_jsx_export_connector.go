package canvas

import (
	"cmp"
	"fmt"
	"math"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
)

func (e *nativeJSXExport) connectorProps(id figcodec.ID, frame *figcodec.GeneratedFrame, line figcodec.GeneratedSlot) error {
	ctx, doc := e.session.ctx, e.session.doc
	var drawn [2]figcodec.VectorPoint
	haveRoute := false
	for i, end := range [...]struct{ field, prop string }{{"connectorStart", "from"}, {"connectorEnd", "to"}} {
		record, _ := frame.Fields[end.field].(map[string]any)
		target, bound := nativeJSXConnectorTarget(record)
		magnet, _ := record["magnet"].(string)
		if bound && e.writeConnectorName(end.prop, target, magnet) {
			continue
		}
		var point figcodec.VectorPoint
		if bound {
			if !haveRoute {
				var err error
				drawn, err = doc.LiveConnectorEnds(ctx, id)
				if err != nil {
					return err
				}
				haveRoute = true
			}
			point = drawn[i]
		} else {
			position, _ := record["position"].(map[string]any)
			x, _ := position["x"].(float32)
			y, _ := position["y"].(float32)
			point = figcodec.VectorPoint{X: float64(x), Y: float64(y)}
		}
		e.out.literalAttr(end.prop, map[string]float64{"x": point.X, "y": point.Y})
	}
	for _, entry := range [...]struct{ field, prop, fallback, omit string }{
		{"connectorLineStyle", "line", "ELBOWED", "ELBOWED"},
		{"connectorStartCap", "startCap", "ROUND", "NONE"},
		{"connectorEndCap", "endCap", "ARROW_LINES", "ARROW_LINES"},
	} {
		if value, _ := frame.Fields[entry.field].(string); cmp.Or(value, entry.fallback) != entry.omit {
			e.out.attr(entry.prop, strings.ToLower(cmp.Or(value, entry.fallback)))
		}
	}
	strokes, err := e.figJamPaints(id, line, "strokePaints", "styleIdForStrokeFill")
	if err != nil {
		return err
	}
	if len(strokes) != 0 {
		if len(strokes) != 1 || strokes[0].Kind != "SOLID" || !nativeJSXNormalBlend(strokes[0].BlendMode) {
			return fmt.Errorf("JSX export cannot represent this connector stroke.")
		}
		if color := nativeJSXFigJamHex(strokes[0]); color != "#757575" {
			e.out.attr("stroke", color)
		}
	}
	if weight, ok := line.Authored["strokeWeight"].(float32); ok && weight != 4 {
		e.out.numAttr("strokeWidth", weight)
	}
	if dash := nativeJSXFigJamDash(line); len(dash) != 0 {
		e.out.literalAttr("dashPattern", dash)
	}
	for _, field := range [...]string{"connectorControlPoints", "connectorBezierControlPoints"} {
		if points, _ := frame.Fields[field].([]any); len(points) != 0 {
			e.warn("Connector control points are recalculated from the exported endpoints and line type.")
			break
		}
	}
	return e.out.err
}

func nativeJSXConnectorTarget(record map[string]any) (figcodec.ID, bool) {
	guid, _ := record["endpointNodeID"].(map[string]any)
	session, hasSession := guid["sessionID"].(uint32)
	local, hasLocal := guid["localID"].(uint32)
	id := figcodec.ID{Session: session, Local: local}
	return id, hasSession && hasLocal && id != (figcodec.ID{Session: math.MaxUint32, Local: math.MaxUint32})
}

func (e *nativeJSXExport) writeConnectorName(prop string, target figcodec.ID, magnet string) bool {
	doc := e.session.doc
	if !doc.Within(e.root, target) {
		return false
	}
	node, _ := doc.Node(target)
	if e.endNames == nil {
		e.endNames = make(map[string]figcodec.ID)
		e.collectConnectorNames(e.root)
	}
	if node.Name == "" || e.endNames[node.Name] != target {
		e.warn("Connector endpoints without a unique exported layer name are written as coordinates.")
		return false
	}
	switch magnet {
	case "TOP", "RIGHT", "BOTTOM", "LEFT", "CENTER":
		e.out.attr(prop, node.Name)
		e.out.attr(prop+"Side", strings.ToLower(magnet))
	case "AUTO":
		e.out.attr(prop, node.Name)
	default:
		e.warn("Connector endpoints with magnets unsupported by JSX are written as coordinates.")
		return false
	}
	return true
}

func (e *nativeJSXExport) collectConnectorNames(id figcodec.ID) {
	node, found := e.session.doc.Node(id)
	if !found || node.Kind == "CONNECTOR" {
		return
	}
	if _, exists := e.endNames[node.Name]; exists {
		e.endNames[node.Name] = figcodec.ID{}
	} else {
		e.endNames[node.Name] = id
	}
	if node.Kind != "INSTANCE" {
		for _, child := range node.Children {
			e.collectConnectorNames(child)
		}
	}
}
