package canvas

import (
	"cmp"
	"encoding/base64"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"html"
	"math"
	"slices"
	"strconv"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
	figpreview "github.com/godeps/gofig/preview"
	figrender "github.com/godeps/gofig/render"
)

func (s *nativeSession) exportImage(arguments jsontext.Value) (Reply, error) {
	input := struct {
		IDs     []string `json:"ids"`
		Format  string   `json:"format"`
		Scale   float64  `json:"scale"`
		MaxEdge float64  `json:"maxEdge"`
		Path    string   `json:"path"`
	}{Format: "PNG", Scale: 1, MaxEdge: 1280}
	if err := readNativeArgs(arguments, &input); err != nil {
		return Reply{}, err
	}
	if input.Path != "" {
		return Reply{}, errors.New("Tools cannot write files; the worker publishes approved artifacts.")
	}
	if input.IDs != nil && len(input.IDs) == 0 || input.Scale <= 0 || input.Scale > 16 || input.MaxEdge <= 0 || input.MaxEdge > 4096 {
		return Reply{}, errors.New("Invalid image export size or selection.")
	}
	var format figrender.RasterFormat
	var mime string
	switch input.Format {
	case "PNG":
		format, mime = figrender.FormatPNG, "image/png"
	case "JPG":
		format, mime = figrender.FormatJPEG, "image/jpeg"
	case "WEBP":
		format, mime = figrender.FormatWebP, "image/webp"
	default:
		return Reply{}, errors.New("Image format must be PNG, JPG or WEBP.")
	}
	reader, err := s.generatedExportReader(input.IDs)
	if err != nil {
		return Reply{}, err
	}
	selection, err := reader.imageExportSelection(input.IDs)
	if err != nil {
		return Reply{}, err
	}
	doc, err := reader.doc.ResolvedBooleanEdits(s.ctx)
	if err != nil {
		return Reply{}, err
	}
	projected := *reader
	projected.doc = doc
	if doc != reader.doc {
		projected.layout = nil
	}
	isolated := selection.isolatedOccurrence()
	bounds, scaleEdge, err := projected.scopedExportBounds(selection)
	if err != nil {
		return Reply{}, err
	}
	for _, value := range input.IDs {
		if selection.pending[value] {
			return Reply{}, fmt.Errorf("Image export instance layer %q was not found or is hidden.", value)
		}
	}
	if !bounds.valid() {
		return Reply{}, errors.New("There are no visible layers to export.")
	}
	// 工具按所选图层的页面边界限制比例，工作进程另按实际编码范围限制像素。
	width, height := bounds[2]-bounds[0], bounds[3]-bounds[1]
	scale := min(input.Scale, input.MaxEdge/scaleEdge, 1600/max(width, height))
	viewport := figpreview.Viewport{
		Bounds: bounds.viewportBounds(), Width: max(1, int(math.Ceil(width*scale))),
		Height: max(1, int(math.Ceil(height*scale))),
	}
	// 像素向上取整，但不能因此横向或纵向拉伸图层。
	viewport.Bounds.Width = float32(float64(viewport.Width) / scale)
	viewport.Bounds.Height = float32(float64(viewport.Height) / scale)
	frame, err := projected.currentLayout().ScopedSelectionFrame(s.ctx, selection.ids, selection.paths, isolated, viewport)
	if err != nil {
		return Reply{}, err
	}
	// 单独导出图层时保留背景透明度。
	frame.BackgroundARGB = 0
	data, err := s.backend.Renderer.ExportRaster(s.ctx, frame, format)
	if err != nil {
		return Reply{}, err
	}
	if len(data) > maxImage {
		return Reply{}, errors.New("Image export exceeds its byte budget.")
	}
	return Reply{
		Text:  "Rendered the requested layer.",
		Image: &Image{MIME: mime, Base64: base64.StdEncoding.EncodeToString(data)},
	}, nil
}

type imageSelection struct {
	ids      []figcodec.ID
	paths    figpreview.OccurrencePaths
	physical map[figcodec.ID]bool
	pending  map[string]bool
}

func (selection imageSelection) isolatedOccurrence() bool {
	return len(selection.physical) == 0 && len(selection.pending) == 1
}

func (s *nativeSession) imageExportSelection(values []string) (imageSelection, error) {
	if len(values) == 0 {
		page, _ := s.doc.Node(s.page)
		return imageSelection{ids: page.Children}, nil
	}
	full := make(map[figcodec.ID]bool)
	paths := make(figpreview.OccurrencePaths)
	pending := make(map[string]bool)
	branches := make(map[figcodec.ID]bool)
	for _, value := range values {
		occurrence := strings.Contains(value, "/")
		resolve := figcodec.ParseID
		if occurrence {
			resolve = s.occurrenceOwner
		}
		id, err := resolve(value)
		if err != nil || !s.doc.Within(s.page, id) || s.doc.IsUnprojectedInstanceDescendant(id) {
			return imageSelection{}, fmt.Errorf("Image export layer %q was not found.", value)
		}
		if occurrence {
			if !pending[value] {
				pending[value] = true
				paths[id] = append(paths[id], value)
			}
		} else {
			full[id] = true
		}
		for current := id; !branches[current]; {
			branches[current] = true
			if current == s.page {
				break
			}
			node, _ := s.doc.Node(current)
			current = node.Parent
		}
	}
	for id := range full {
		if owner, ok := s.projectedConnectorLineOwner(id); ok {
			// 同时选择连接线宿主和 Line 时，只保留更具体的 Line。
			delete(full, owner.ID)
		}
	}
	// 按页面叠放顺序选取根，完整选中的祖先自然覆盖其物理和实例后代。
	ids := make([]figcodec.ID, 0, len(full)+len(paths))
	var visit func(figcodec.ID)
	visit = func(id figcodec.ID) {
		if !branches[id] {
			return
		}
		if full[id] || len(paths[id]) != 0 {
			ids = append(ids, id)
			if full[id] {
				delete(paths, id)
			}
			return
		}
		node, _ := s.doc.Node(id)
		for _, child := range s.doc.ChildrenInPaintOrder(node) {
			visit(child)
		}
		if node.IsGeneratedFrame() {
			for _, slot := range s.generatedOwners[id] {
				visit(slot.id)
			}
		}
	}
	visit(s.page)
	return imageSelection{ids: ids, paths: paths, physical: full, pending: pending}, nil
}

func (s *nativeSession) exportBounds(ids []figcodec.ID) (figcodec.Bounds, bool, error) {
	bounds, _, err := s.scopedExportBounds(imageSelection{ids: ids})
	return bounds.viewportBounds(), bounds.valid(), err
}

func (s *nativeSession) scopedExportBounds(selection imageSelection) (visualBounds, float64, error) {
	styles := figcodec.NewStyleResolver(s.doc)
	total := noVisualBounds()
	requested := noVisualBounds()
	hasOccurrence := len(selection.pending) != 0
	isolated := selection.isolatedOccurrence()
	roots := selection.ids
	connectorLines, err := s.selectedConnectorArrowLines(selection)
	if err != nil {
		return visualBounds{}, 0, err
	}
	useNominalScale := hasOccurrence || len(connectorLines) != 0
	if len(connectorLines) != 0 {
		// 投影槽不在物理子层列表内。选中的上层容器覆盖线时，线仍单独计入裁切范围。
		roots = slices.Clone(roots)
		for id := range connectorLines {
			if !slices.Contains(selection.ids, id) {
				roots = append(roots, id)
			}
		}
	}
	var clip *visualBounds
	err = s.currentLayout().WalkScopedVisibleGeometry(s.ctx, roots, selection.paths, isolated, func(layer figpreview.VisibleGeometry, children func() error) error {
		node := layer.Node
		selected := selection.physical[node.ID]
		if layer.Occurrence != nil && layer.Occurrence.Path != node.ID.String() {
			selected = selection.pending[layer.Occurrence.Path]
			delete(selection.pending, layer.Occurrence.Path)
		}
		previous := clip
		defer func() { clip = previous }()
		box := [4]float32{0, 0, node.Width, node.Height}
		if useNominalScale && selected {
			requested = requested.union(transformVisualBounds(box, layer.PageTransform))
		}
		if hasOccurrence && selected {
			// 显式选中的后代单独计入编码范围，即使它已由选中的祖先绘制。
			clip = nil
		}
		matrix := exportMatrix(layer.Transform)
		clipTransform := layer.Transform
		if !isolated {
			// TS 以页面原点和名义尺寸构造每层的范围，并绕名义中心应用图层自身的变换。
			// 实际绘制使用累积的页面变换。
			x, y := layer.Transform[2], layer.Transform[5]
			matrix = reviewLocalMatrix(node, x, y)
			clipTransform = [6]float32{1, 0, x, 0, 1, y}
		}
		extent, err := s.layerExportBounds(layer, styles, matrix)
		if err != nil {
			return err
		}
		if connectorLines[node.ID] && selected {
			pad, err := s.connectorLineArrowOverflow(node, styles)
			if err != nil {
				return err
			}
			if pad > 0 {
				nominal := transformVisualBounds(box, matrix)
				extent = extent.union(visualBounds{nominal[0] - float64(pad), nominal[1] - float64(pad), nominal[2] + float64(pad), nominal[3] + float64(pad)})
			}
		}
		if clip != nil {
			extent = extent.intersection(*clip)
		}
		if extent.valid() {
			total = total.union(extent)
		}
		if node.ClipsContent && !node.UniformContainerFill() && len(node.Children) != 0 {
			next := transformVisualBounds(box, clipTransform)
			if clip != nil {
				next = next.intersection(*clip)
			}
			clip = &next
		}
		return children()
	})
	if err != nil || !total.valid() {
		return visualBounds{}, 0, err
	}
	scaleEdge := max(total[2]-total[0], total[3]-total[1])
	if edge := max(requested[2]-requested[0], requested[3]-requested[1]); edge > 0 {
		scaleEdge = edge
	}
	return total, scaleEdge, nil
}

func (s *nativeSession) selectedConnectorArrowLines(selection imageSelection) (map[figcodec.ID]bool, error) {
	if len(s.generatedSlots) == 0 {
		return nil, nil
	}
	lines := make(map[figcodec.ID]bool)
	for id := range selection.physical {
		owner, ok := s.projectedConnectorLineOwner(id)
		if !ok {
			continue
		}
		frame, err := s.doc.GeneratedFrame(s.ctx, owner.ID)
		if err != nil {
			return nil, err
		}
		start, _ := frame.Fields["connectorStartCap"].(string)
		end, _ := frame.Fields["connectorEndCap"].(string)
		if connectorArrowCap(start) || connectorArrowCap(cmp.Or(end, "ARROW_LINES")) {
			lines[id] = true
		}
	}
	return lines, nil
}

func (s *nativeSession) projectedConnectorLineOwner(id figcodec.ID) (figcodec.Node, bool) {
	slot, ok := s.generatedSlots[id]
	if !ok || slot.slot != 0 {
		return figcodec.Node{}, false
	}
	owner, _ := s.doc.Node(slot.owner)
	return owner, owner.Kind == "CONNECTOR"
}

func (s *nativeSession) connectorLineArrowOverflow(node figcodec.Node, styles *figcodec.StyleResolver) (float32, error) {
	if node.StrokeWeight <= 0 {
		return 0, nil
	}
	paints, err := styles.Paints(s.ctx, node.ID, true)
	if err != nil {
		return 0, err
	}
	if !slices.ContainsFunc(paints, func(paint figcodec.Paint) bool { return paint.Visible }) {
		return 0, nil
	}
	// TS 的矢量端帽已存入顶点。投影将端帽烘焙成路径，导出仍须保留最坏情况下
	// 箭头伸出名义边界的空间，即等边三角箭头从尖端到任一底角的距离。
	return float32(math.Hypot(5, 5/math.Sqrt(3))) * node.StrokeWeight, nil
}

func connectorArrowCap(cap string) bool {
	switch cap {
	case "ARROW_LINES", "ARROW_EQUILATERAL", "TRIANGLE_FILLED", "DIAMOND_FILLED", "CIRCLE_FILLED":
		return true
	default:
		return false
	}
}

func (s *nativeSession) layerExportBounds(layer figpreview.VisibleGeometry, styles *figcodec.StyleResolver, matrix [6]float64) (visualBounds, error) {
	node := layer.Node
	local, err := s.strokedBounds(node, styles, layer.Occurrence)
	if err != nil {
		return visualBounds{}, err
	}
	own := transformVisualBounds(local, matrix)
	if node.Kind == "TEXT" {
		var textHeight float32
		switch {
		case layer.Occurrence != nil:
			textHeight, err = s.currentLayout().OccurrenceInlineTextExportHeight(s.ctx, layer)
		case node.HangingList:
			textHeight, err = s.currentLayout().HangingListExportHeight(s.ctx, node)
		}
		if err != nil {
			return visualBounds{}, fmt.Errorf("计算文字图层 %s 的导出布局: %w", node.ID, err)
		}
		if textHeight > node.Height {
			own = own.union(transformVisualBounds([4]float32{0, 0, node.Width, textHeight}, matrix))
		}
	}
	// 同一图层上的阴影共用源轮廓，按各边最远的延伸取并集。
	extent := own
	for _, effect := range layer.Effects {
		switch effect.Kind {
		case "DROP_SHADOW", "LAYER_BLUR", "FOREGROUND_BLUR":
			blur := effect.Radius + effect.Spread
			// 渲染器在图层坐标中应用滤镜，阴影也随祖先的变换旋转。
			expanded := [4]float32{
				local[0] - blur - max(0, -effect.X), local[1] - blur - max(0, -effect.Y),
				local[2] + blur + max(0, effect.X), local[3] + blur + max(0, effect.Y),
			}
			extent = extent.union(transformVisualBounds(expanded, matrix))
		}
	}
	// FIG 可保存延伸到名义宽高以外的填充路径，包括带缩放的实例覆盖。
	outline := figcodec.OccurrenceOutline{Source: node.ID, Scale: [2]float64{1, 1}}
	if layer.Occurrence != nil {
		outline = layer.Occurrence.FillOutline
	}
	paths := outline.Paths
	if paths == nil && (node.Kind == "VECTOR" || node.Kind == "BOOLEAN_OPERATION" || node.Kind == "LINE" || node.Kind == "STAR" || node.IsPolygon() || node.Kind == "ELLIPSE" || node.HasCustomCorners()) {
		paths, err = s.doc.Geometry(s.ctx, outline.Source, false)
		if err != nil {
			return visualBounds{}, err
		}
	}
	for _, path := range paths {
		box, ok, err := figcodec.PathCoordinateBounds(s.ctx, path.Commands)
		if err != nil {
			return visualBounds{}, err
		}
		if ok {
			xy := [4]float32{float32(box[0] * outline.Scale[0]), float32(box[1] * outline.Scale[1]), float32(box[2] * outline.Scale[0]), float32(box[3] * outline.Scale[1])}
			extent = extent.union(transformVisualBounds(xy, matrix))
		}
	}
	if node.Kind == "TEXT" && node.TextFormat.Decoration != "" && node.TextFormat.Decoration != "NONE" {
		extent[3] += float64(node.FontSize*(.18+.35) + max(1, node.FontSize/16))
	}
	return extent, nil
}

// Compute raster extents in scene precision through ceil(pixel extent). The
// rendering viewport only needs float32 after its pixel dimensions are known.
type visualBounds [4]float64

func (b visualBounds) viewportBounds() figcodec.Bounds {
	return figcodec.Bounds{X: float32(b[0]), Y: float32(b[1]), Width: float32(b[2] - b[0]), Height: float32(b[3] - b[1])}
}

func exportMatrix(m [6]float32) [6]float64 {
	return [6]float64{float64(m[0]), float64(m[1]), float64(m[2]), float64(m[3]), float64(m[4]), float64(m[5])}
}

func noVisualBounds() visualBounds {
	return visualBounds{math.MaxFloat64, math.MaxFloat64, -math.MaxFloat64, -math.MaxFloat64}
}
func (a visualBounds) union(b visualBounds) visualBounds {
	return visualBounds{min(a[0], b[0]), min(a[1], b[1]), max(a[2], b[2]), max(a[3], b[3])}
}
func (a visualBounds) intersection(b visualBounds) visualBounds {
	return visualBounds{max(a[0], b[0]), max(a[1], b[1]), min(a[2], b[2]), min(a[3], b[3])}
}

func (a visualBounds) valid() bool { return a[0] < a[2] && a[1] < a[3] }

func transformVisualBounds[T float32 | float64](rect [4]float32, m [6]T) visualBounds {
	result := noVisualBounds()
	for _, x := range [...]float32{rect[0], rect[2]} {
		for _, y := range [...]float32{rect[1], rect[3]} {
			px, py := float64(m[0])*float64(x)+float64(m[1])*float64(y)+float64(m[2]), float64(m[3])*float64(x)+float64(m[4])*float64(y)+float64(m[5])
			result = result.union(visualBounds{px, py, px, py})
		}
	}
	return result
}

func (s *nativeSession) strokedBounds(node figcodec.Node, styles *figcodec.StyleResolver, occurrence *figcodec.InstanceOccurrence) ([4]float32, error) {
	bounds := [4]float32{0, 0, node.Width, node.Height}
	if node.Kind == "TEXT_PATH" {
		box, err := s.doc.PathTextBounds(s.ctx, node)
		if err != nil {
			return bounds, err
		}
		bounds = [4]float32{box.X, box.Y, box.X + box.Width, box.Y + box.Height}
	}
	if !node.HasStrokeWidth() {
		return bounds, nil
	}
	var paints []figcodec.Paint
	var err error
	if occurrence == nil {
		paints, err = styles.Paints(s.ctx, node.ID, true)
	} else {
		paints, err = styles.OccurrencePaints(s.ctx, *occurrence, true)
	}
	if err != nil {
		return bounds, err
	}
	hasPaint := slices.ContainsFunc(paints, func(paint figcodec.Paint) bool {
		return paint.Visible && (paint.Opacity > 0 || paint.Bound)
	})
	if !hasPaint {
		return bounds, nil
	}
	if node.Kind == "TEXT" || node.Kind == "TEXT_PATH" {
		pad := float32(0)
		switch node.StrokeAlign {
		case "OUTSIDE":
			pad = node.StrokeWeight
		case "CENTER":
			pad = node.StrokeWeight / 2
		}
		bounds = [4]float32{bounds[0] - pad, bounds[1] - pad, bounds[2] + pad, bounds[3] + pad}
		if node.Kind == "TEXT_PATH" || node.StrokeAlign == "INSIDE" {
			return bounds, nil
		}
		// 独立的字形描边可超出文字框，尤其在旧文件保存了较短的新文本后。
	}
	var shape figcodec.StrokeShape
	if occurrence == nil {
		shape, err = s.doc.StrokeShape(s.ctx, node)
	} else {
		shape, err = s.doc.OccurrenceStrokeShape(s.ctx, *occurrence)
	}
	if err != nil {
		return bounds, err
	}
	if node.StrokeAlign == "INSIDE" && shape.Clip != nil {
		return bounds, nil
	}
	for _, outline := range shape.Outlines {
		extent, found, err := figcodec.PathCoordinateBounds(s.ctx, outline.Commands)
		if err != nil {
			return bounds, err
		}
		if found {
			bounds = [4]float32{min(bounds[0], float32(extent[0])), min(bounds[1], float32(extent[1])),
				max(bounds[2], float32(extent[2])), max(bounds[3], float32(extent[3]))}
		}
	}
	if len(shape.Outlines) != 0 {
		return bounds, nil
	}
	if shape.Sides != nil {
		share := float32(0.5)
		switch node.StrokeAlign {
		case "INSIDE":
			share = 0
		case "OUTSIDE":
			share = 1
		}
		top, right, bottom, left := shape.Sides[0]*share, shape.Sides[1]*share, shape.Sides[2]*share, shape.Sides[3]*share
		if len(shape.Dashes) != 0 && (shape.Cap == "ROUND" || shape.Cap == "SQUARE") {
			// 带端点的独立边虚线也可能沿直边的切向伸出。
			top, right, bottom, left = max(top, shape.Sides[1]/2, shape.Sides[3]/2),
				max(right, shape.Sides[0]/2, shape.Sides[2]/2), max(bottom, shape.Sides[1]/2, shape.Sides[3]/2),
				max(left, shape.Sides[0]/2, shape.Sides[2]/2)
		}
		return [4]float32{-left, -top, node.Width + right, node.Height + bottom}, nil
	}
	if shape.FittedLine {
		length := float32(math.Hypot(float64(node.Width), float64(node.Height)))
		if length == 0 {
			return bounds, nil
		}
		return [4]float32{0, -node.Width / length * node.StrokeWeight,
			node.Width + node.Height/length*node.StrokeWeight, node.Height}, nil
	}
	if node.StrokeAlign == "INSIDE" && len(shape.Centerline) == 0 {
		return bounds, nil
	}
	pad := node.StrokeWeight / 2
	if len(shape.Centerline) != 0 {
		extent, found, err := figcodec.PathCoordinateBounds(s.ctx, shape.Centerline)
		if err != nil {
			return bounds, err
		}
		if found {
			bounds = [4]float32{min(bounds[0], float32(extent[0])), min(bounds[1], float32(extent[1])),
				max(bounds[2], float32(extent[2])), max(bounds[3], float32(extent[3]))}
		}
		if shape.Cap == "SQUARE" {
			pad = node.StrokeWeight
		}
	} else if node.StrokeAlign == "OUTSIDE" {
		pad = node.StrokeWeight
	}
	if (len(shape.Centerline) != 0 || node.Arc != nil) && (node.StrokeJoin == "" || node.StrokeJoin == "MITER") {
		limit := float32(4)
		if shape.MiterLimit != nil {
			limit = *shape.MiterLimit
		}
		pad *= max(1, limit)
	}
	return [4]float32{bounds[0] - pad, bounds[1] - pad, bounds[2] + pad, bounds[3] + pad}, nil
}

func (s *nativeSession) getJSX(arguments jsontext.Value) (Reply, error) {
	var input struct {
		ID   string `json:"id"`
		Path string `json:"path"`
	}
	if err := readNativeArgs(arguments, &input); err != nil {
		return Reply{}, err
	}
	if input.Path != "" {
		return Reply{}, errors.New("This document tool only returns JSX inline.")
	}
	reader, id, err := s.layerReader(input.ID)
	if err != nil {
		return Reply{}, err
	}
	if strings.Contains(input.ID, "/") {
		return reader.exportNativeOccurrenceJSX(input.ID)
	}
	return reader.exportNativeJSX(id)
}

type nativeJSXWriter struct {
	prefix strings.Builder
	length int
	err    error
}

// write 只保留响应前缀，但继续计算 UTF-16 总长度。截断落在代理对中间时，
// 用单个替换字符保留计量边界及有效的 JSON 字符串。
func (w *nativeJSXWriter) write(value string) {
	if w.err != nil {
		return
	}
	remaining := max(nativeJSXLimit-w.length, 0)
	if remaining == 0 && len(value) == 1 {
		w.length++
		return
	}
	cut := len(value)
	units := 0
	split := false
	for start, r := range value {
		width := 1
		if r > 0xffff {
			width = 2
		}
		if units <= remaining && units+width > remaining {
			cut = start
			split = units < remaining
		}
		units += width
	}
	w.length += units
	w.prefix.WriteString(value[:cut])
	if split {
		w.prefix.WriteRune('�')
	}
}

func (w *nativeJSXWriter) attr(name, value string) {
	w.write(" " + name + "=")
	if strings.ContainsFunc(value, func(r rune) bool { return r < 32 || r == 0x2028 || r == 0x2029 }) {
		w.write("{")
		w.quote(value)
		w.write("}")
		return
	}
	w.write(`"`)
	start := 0
	for i := range len(value) {
		switch value[i] {
		case '&', '<', '>', '"', '\'':
			w.write(value[start:i])
			w.write(html.EscapeString(value[i : i+1]))
			start = i + 1
		}
	}
	w.write(value[start:])
	w.write(`"`)
}

func (w *nativeJSXWriter) quote(value string) {
	w.write(`"`)
	start := 0
	for i, r := range value {
		var escape string
		switch r {
		case '"':
			escape = `\"`
		case '\\':
			escape = `\\`
		case '<':
			escape = `\u003c`
		case '>':
			escape = `\u003e`
		default:
			if r >= 32 && r != 0x2028 && r != 0x2029 {
				continue
			}
			escape = fmt.Sprintf(`\u%04x`, r)
		}
		w.write(value[start:i])
		w.write(escape)
		start = i + len(string(r))
	}
	w.write(value[start:])
	w.write(`"`)
}

func (w *nativeJSXWriter) number(value float64, bits int) {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		w.err = errors.New("JSX export found a non-finite number.")
		return
	}
	w.write(strconv.FormatFloat(value, 'g', -1, bits))
}

func (w *nativeJSXWriter) numAttr(name string, value float32) {
	w.write(" " + name + "={")
	w.number(float64(value), 32)
	w.write("}")
}

func (w *nativeJSXWriter) boolAttr(name string, value bool) {
	w.write(" " + name + "={" + strconv.FormatBool(value) + "}")
}
