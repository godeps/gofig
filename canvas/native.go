package canvas

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"image"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/godeps/gofig/bundle"
	figcodec "github.com/godeps/gofig/codec"
	figprepare "github.com/godeps/gofig/prepare"
	figpreview "github.com/godeps/gofig/preview"
	figrender "github.com/godeps/gofig/render"
)

// Native 为每个任务打开独立 Go FIG 文档并使用原生库生成预览。
type Native struct {
	Renderer *figrender.Renderer
	Font     string
	Fallback Local
}

type nativeSession struct {
	ctx                 context.Context
	spec                Spec
	backend             Native
	doc                 *figcodec.Document
	input               *os.File
	page                figcodec.ID
	paged               bool
	pageBlock           error
	pendingReviews      map[figcodec.ID]bool
	selection           []figcodec.ID
	assets              []nativeAsset
	revision            int
	previewed           int
	calls               int
	beforeText          *textGeometry
	literalEdit         bool
	layout              *figpreview.LayoutView
	layoutRevision      int
	readSources         map[figcodec.ID]bool
	readSourcesRevision int
	dependencyView      bool
	designStyles        *figcodec.StyleResolver
	// 仅本次会话取得所有权的插槽支持后续结构编辑。
	claimedSlots    map[string]bool
	designWarnings  []string
	generatedOwners map[figcodec.ID][]nativeGeneratedChild
	generatedSlots  map[figcodec.ID]nativeGeneratedSlot
	generatedTarget figcodec.ID
}

const nativeCanvasRendering = `Use native document tools for editable FIG layers. Inspect the current page and selection before editing.
If the request needs an original image, call generate_image once when available. For a new poster with a full-bleed photo and editable copy, call compose_poster with the returned imageHash and the editable text layers. Reuse that hash for any layout corrections.

Use render with static JSX as shown below for other layouts. Replace REGISTERED_HASH with the exact imageHash returned by generate_image or a registered reference. Keep the Rectangle before the Text to overlay editable text on the original image.

<Frame name="Poster" w={480} h={320}>
  <Rectangle name="Photo" x={0} y={0} w={480} h={320} fills={[{type:"IMAGE",imageHash:"REGISTERED_HASH",imageScaleMode:"FILL"}]} />
  <Text name="Headline" x={30} y={40} w={400} h={52} size={30} weight="bold" color="#ffffff">Headline text</Text>
</Frame>

Use Frame (View), Group or Section to organize layers. Use Rectangle (Rect), Ellipse, Line, Star, Polygon or Vector for shapes. Create editable text with Text, Span and Paragraph. Component, ComponentSet and Instance create reusable content. FigJam supports Sticky, Shape and Connector. Use w, h, x and y for geometry, bg for a frame background, and color on Text. Use static literal properties. After rendering, check the layout with a single preview. Finish with a short summary when the preview matches the request. The host will perform the final visual review.`

// Open 建立 Go 画布会话。
func (n Native) Open(ctx context.Context, spec Spec) (Session, Reply, error) {
	if ValidateSkills(spec.Skills) != nil {
		return nil, Reply{}, ErrProtocol
	}
	if n.Renderer == nil || n.Font == "" {
		return nil, Reply{}, ErrUnavailable
	}
	spec.Skills = slices.Clone(spec.Skills)
	session := &nativeSession{ctx: ctx, spec: spec, backend: n, previewed: -1}
	reply, err := session.start()
	if err != nil {
		session.Close()
		if n.Fallback.Executable != "" && ctx.Err() == nil && errors.Is(err, figprepare.ErrUnsupported) {
			slog.Info("canvas engine selected", "run_id", spec.RunID, "engine", "ts", "reason", "unsupported_native_document")
			return n.Fallback.Open(ctx, spec)
		}
		return nil, Reply{}, err
	}
	slog.Info("canvas engine selected", "run_id", spec.RunID, "engine", "go")
	return session, reply, nil
}

func (s *nativeSession) start() (Reply, error) {
	if err := s.openDocument(); err != nil {
		return Reply{}, err
	}
	if err := s.selectPage(); err != nil {
		return Reply{}, err
	}
	s.paged = s.input != nil && s.doc.NodeCount() > int(bundle.MaxNodes)
	if s.input != nil {
		var roots []figcodec.ID
		if len(s.selection) != 0 || s.paged {
			// 有选区时，正常预览和最终交付仍会重绘它所属的整页。
			roots = []figcodec.ID{s.page}
		}
		if err := figprepare.CheckCompatibilityWithDrawing(s.ctx, s.doc, s.currentLayout().CheckInstanceDrawing, roots...); err != nil {
			if !s.canBrowsePages() || !isPageCapabilityError(err) {
				return Reply{}, err
			}
			s.pageBlock = err
		}
	}
	if len(s.spec.References) > 3 {
		return Reply{}, ErrProtocol
	}
	var referenceBytes int
	for _, reference := range s.spec.References {
		asset, err := s.readAsset(reference)
		if err != nil {
			return Reply{}, err
		}
		referenceBytes += len(asset.Bytes)
		if referenceBytes > maxRefBytes {
			return Reply{}, ErrProtocol
		}
		s.assets = append(s.assets, asset)
	}
	if len(s.selection) == 1 && len(s.assets) == 0 {
		s.beforeText = s.simpleTextGeometry(s.selection[0])
	}
	reply := Reply{
		Tools:        nativeToolDefinitions(),
		Instructions: nativeCanvasRendering + "\nThe current page is " + s.page.String() + ". Default font: " + s.backend.Font + ".",
	}
	if s.canBrowsePages() {
		reply.Tools = append(reply.Tools, nativePageTools()...)
		reply.Instructions += " Use list_pages and select_page to browse the original document. Each page is checked before editing."
		if s.pageBlock != nil {
			reply.Instructions += " Current page is read-only: " + s.pageBlock.Error()
		}
	}
	if len(s.spec.Skills) > 0 {
		reply.Tools = append(reply.Tools, loadSkillTool())
	}
	selected := "none"
	if len(s.selection) != 0 {
		ids := make([]string, 0, len(s.selection))
		for _, id := range s.selection {
			ids = append(ids, id.String())
		}
		selected = strings.Join(ids, ", ")
	}
	reply.Instructions += " Selected layer IDs: " + selected + "."
	if len(s.assets) > 0 {
		var hints []nativeAssetInfo
		for _, asset := range s.assets {
			hints = append(hints, asset.Info)
			reply.Images = append(reply.Images, asset.Preview)
		}
		text, err := json.Marshal(hints)
		if err != nil {
			return Reply{}, err
		}
		reply.Instructions += " Registered images: " + string(text)
	}
	if s.input == nil {
		baseline, err := s.writeArtifact("baseline.fig", maxFIG, func(out io.Writer) error { return s.doc.Write(s.ctx, out) })
		if err != nil {
			return Reply{}, err
		}
		reply.Baseline = &baseline
	}
	return reply, nil
}

func (s *nativeSession) openDocument() error {
	if s.spec.InputPath == "" {
		var err error
		s.doc, err = figcodec.NewDocument(s.ctx, "Page 1")
		return err
	}
	file, err := os.Open(s.spec.InputPath)
	if err != nil {
		return err
	}
	s.input = file
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > maxFIG {
		return ErrProtocol
	}
	archive, err := figcodec.OpenArchive(file, info.Size())
	if err != nil {
		return err
	}
	s.doc, err = figcodec.OpenDocument(s.ctx, archive)
	return err
}

func (s *nativeSession) selectPage() error {
	pages := s.doc.Pages()
	for _, id := range s.spec.SelectionIDs {
		selection, err := figcodec.ParseID(id)
		if err != nil || s.doc.IsUnprojectedInstanceDescendant(selection) {
			return ErrProtocol
		}
		s.selection = append(s.selection, selection)
	}
	for _, page := range pages {
		node, found := s.doc.Node(page)
		if !found || node.Internal {
			continue
		}
		suitable := true
		for _, target := range s.selection {
			suitable = suitable && s.doc.Within(page, target)
		}
		if suitable {
			s.page = page
			return nil
		}
	}
	return ErrProtocol
}

func (s *nativeSession) Close() {
	if s.input != nil {
		_ = s.input.Close()
	}
}

func (s *nativeSession) Do(cmd Command) (Reply, error) {
	if err := s.ctx.Err(); err != nil {
		return Reply{}, err
	}
	if s.pageBlock != nil && (cmd.Action == "preview" || cmd.Action == "finalize" || cmd.Action == "tool" && !isPageReadTool(cmd.Name)) {
		return Reply{Error: s.pageBlock.Error()}, nil
	}
	var reply Reply
	var err error
	switch cmd.Action {
	case "tool":
		s.calls++
		if s.calls > s.spec.MaxSteps*8 {
			return Reply{Error: "The document tool budget is exhausted."}, nil
		}
		before := s.revision
		reply, err = s.tool(cmd.Name, cmd.Args)
		if s.canBrowsePages() && s.revision != before {
			if s.pendingReviews == nil {
				s.pendingReviews = make(map[figcodec.ID]bool)
			}
			s.pendingReviews[s.page] = true
		}
	case "asset":
		if cmd.Reference == nil || len(s.assets) >= 4 {
			return Reply{}, ErrProtocol
		}
		asset, assetErr := s.readAsset(*cmd.Reference)
		if assetErr != nil {
			return Reply{Error: "Could not register the image asset."}, nil
		}
		s.assets = append(s.assets, asset)
		s.previewed = -1
		reply, err = marshalNativeReply(asset.Info)
		reply.Image = &asset.Preview
	case "preview":
		reply, err = s.preview(cmd.ExpectedText)
	case "finalize":
		reply, err = s.finalize()
	default:
		return Reply{}, ErrProtocol
	}
	if ctxErr := s.ctx.Err(); ctxErr != nil {
		return Reply{}, ctxErr
	}
	if err != nil {
		return Reply{Error: err.Error()}, nil
	}
	return reply, nil
}

type nativeAssetInfo struct {
	Name      string `json:"name"`
	ImageHash string `json:"imageHash"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	Required  bool   `json:"required"`
}

type nativeAsset struct {
	Bytes   []byte
	Info    nativeAssetInfo
	Preview Image
}

func (s *nativeSession) readAsset(reference Reference) (nativeAsset, error) {
	file, err := os.Open(reference.Path)
	if err != nil {
		return nativeAsset{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > maxImage {
		return nativeAsset{}, ErrProtocol
	}
	data, err := io.ReadAll(io.LimitReader(file, maxImage+1))
	if err != nil || int64(len(data)) != info.Size() || fmt.Sprintf("%x", sha256.Sum256(data)) != reference.SHA256 {
		return nativeAsset{}, ErrProtocol
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != "png" && format != "jpeg" && format != "webp" || config.Width < 1 || config.Height < 1 || int64(config.Width)*int64(config.Height) > 16_000_000 {
		return nativeAsset{}, ErrProtocol
	}
	width, height, _ := scaledDimensions(float32(config.Width), float32(config.Height), 1024)
	jpeg, err := s.backend.Renderer.Raster(s.ctx, figrender.Frame{
		Width: width, Height: height, BackgroundARGB: 0xffffffff,
		Draws: []figrender.Draw{{
			Op: figrender.Image, Width: float32(width), Height: float32(height), ARGB: 0xff000000,
			Transform: [6]float32{1, 0, 0, 0, 1, 0}, Encoded: data,
		}},
	}, figrender.FormatReferenceJPEG)
	if err != nil {
		return nativeAsset{}, err
	}
	hash := sha1.Sum(data)
	return nativeAsset{
		Bytes: data,
		Info: nativeAssetInfo{
			Name: reference.Name, ImageHash: hex.EncodeToString(hash[:]),
			Width: config.Width, Height: config.Height, Required: reference.Required,
		},
		Preview: Image{MIME: "image/jpeg", Base64: base64.StdEncoding.EncodeToString(jpeg)},
	}, nil
}

func nativeImage(data []byte) Image {
	return Image{MIME: "image/png", Base64: base64.StdEncoding.EncodeToString(data)}
}

func marshalNativeReply(value any) (Reply, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return Reply{}, err
	}
	const limit = 64_000
	text := string(data)
	if len(text) > limit {
		// 已发布的工具协议按 JavaScript 字符串的 UTF-16 单元数截取 JSON 文本。
		remaining := limit
		for offset, char := range text {
			units := utf16.RuneLen(char)
			if units > remaining {
				text = text[:offset]
				if remaining > 0 {
					// 边界截断代理对时，Go 协议保留合法的 Unicode 文本。
					text += "�"
				}
				break
			}
			remaining -= units
		}
	}
	return Reply{Text: text}, nil
}

func (s *nativeSession) preview(expectedText string) (Reply, error) {
	frame, view, err := s.buildFrame(1024)
	if err != nil {
		return Reply{}, err
	}
	png, err := s.backend.Renderer.ReviewPNG(s.ctx, frame)
	if err != nil {
		return Reply{}, err
	}
	missing := s.missingImages(frame)
	reply, err := marshalNativeReply(map[string]any{
		"width": frame.Width, "height": frame.Height, "detachedNodes": view.Detached,
		"canvases":      view.Canvases,
		"missingImages": missing,
	})
	if err == nil {
		s.previewed = s.revision
		delete(s.pendingReviews, s.page)
		image := nativeImage(png)
		reply.Image, reply.Revision = &image, s.revision
		reply.TextLayoutChecked = s.checkLiteralText(expectedText)
	}
	return reply, err
}

func (s *nativeSession) finalize() (Reply, error) {
	if s.revision < 1 || s.previewed != s.revision {
		return Reply{}, errors.New("The candidate requires a reviewed edit.")
	}
	if len(s.pendingReviews) != 0 {
		return Reply{}, errors.New("Preview each edited page before finalizing. list_pages identifies pending pages.")
	}
	frame, view, err := s.buildFrame(8192)
	if err != nil {
		return Reply{}, err
	}
	if len(s.missingImages(frame)) != 0 {
		return Reply{}, errors.New("The candidate must include all required images.")
	}
	png, err := s.backend.Renderer.ReviewPNG(s.ctx, frame)
	if err != nil {
		return Reply{}, err
	}
	output, err := s.writeArtifact("output.fig", maxFIG, func(out io.Writer) error { return s.doc.Write(s.ctx, out) })
	if err != nil {
		return Reply{}, err
	}
	preview, err := s.writeArtifact("preview.png", maxImage, func(out io.Writer) error {
		_, err := out.Write(png)
		return err
	})
	if err != nil {
		return Reply{}, err
	}
	reply := Reply{Output: output, Preview: preview}
	if s.input == nil && len(view.Canvases) == 1 {
		reply.DesignName = view.Canvases[0].Name
	}
	return reply, nil
}

type nativeCanvasView struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Width  float32 `json:"width"`
	Height float32 `json:"height"`
}

type nativePreviewView struct {
	nativeCanvasView
	Canvases []nativeCanvasView
	Detached []nativePageLayer
}

type nativePageLayer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

func previewLayerName(name string) string {
	runes := []rune(name)
	return string(runes[:min(len(runes), 120)])
}

func (s *nativeSession) currentLayout() *figpreview.LayoutView {
	if s.layout == nil || s.layoutRevision != s.revision {
		s.layout = figpreview.NewLayoutView(s.doc, s.backend.Renderer)
		s.layoutRevision = s.revision
	}
	return s.layout
}

func (s *nativeSession) buildFrame(edge int) (figrender.Frame, nativePreviewView, error) {
	doc, err := s.doc.ResolvedBooleanEdits(s.ctx)
	if err != nil {
		return figrender.Frame{}, nativePreviewView{}, err
	}
	projected := *s
	projected.doc = doc
	if doc != s.doc {
		projected.layout = nil
	}
	page, _ := doc.Node(s.page)
	view := nativePreviewView{
		nativeCanvasView: nativeCanvasView{ID: page.ID.String(), Name: page.Name},
		Canvases:         []nativeCanvasView{}, Detached: []nativePageLayer{},
	}
	var roots []figcodec.ID
	var first figcodec.Node
	var frames int
	for _, id := range page.Children {
		n, err := projected.currentLayout().Node(s.ctx, id)
		if err != nil {
			return figrender.Frame{}, view, err
		}
		if !n.Visible || n.Internal {
			continue
		}
		roots = append(roots, id)
		if n.Kind == "FRAME" {
			frames++
			if frames == 1 {
				first = n
			}
			if len(view.Canvases) < 20 {
				view.Canvases = append(view.Canvases, nativeCanvasView{id.String(), previewLayerName(n.Name), n.Width, n.Height})
			}
		}
	}
	var bounds figcodec.Bounds
	if frames == 1 && first.Transform[0] > 0 && first.Transform[4] > 0 && first.Transform[1] == 0 && first.Transform[3] == 0 {
		bounds = figcodec.Bounds{X: first.Transform[2], Y: first.Transform[5], Width: first.Width, Height: first.Height}
		view.ID, view.Name = first.ID.String(), first.Name
		for _, id := range roots {
			if id == first.ID || len(view.Detached) >= 20 {
				continue
			}
			n, _ := doc.Node(id)
			view.Detached = append(view.Detached, nativePageLayer{id.String(), previewLayerName(n.Name), n.Kind})
		}
	} else {
		var exists bool
		bounds, exists, err = projected.pageReviewBounds(roots)
		if err != nil {
			return figrender.Frame{}, view, err
		}
		if !exists {
			return figrender.Frame{}, view, errors.New("The design has no renderable bounds.")
		}
	}
	if bounds.Width <= 0 || bounds.Height <= 0 {
		return figrender.Frame{}, view, errors.New("The design has no renderable bounds.")
	}
	view.Width, view.Height = bounds.Width, bounds.Height
	frame, err := projected.currentLayout().SelectionFrame(s.ctx, []figcodec.ID{s.page}, previewViewport(bounds, edge))
	// The server worker exports the page region over opaque black. Artboard
	// fills and sibling layers are composited over the same surface.
	frame.BackgroundARGB = 0xff000000
	return frame, view, err
}

func (s *nativeSession) missingImages(frame figrender.Frame) []nativeAssetInfo {
	drawn := make(map[string]bool)
	// 归档字形可在整段文字的每条轮廓上共用同一张填充图片。
	type imageSpan struct {
		first *byte
		size  int
	}
	seen := make(map[imageSpan]bool)
	type covered struct {
		bounds imageCoverage
		alpha  float32
	}
	state := covered{bounds: imageCoverage{maxX: float32(frame.Width), maxY: float32(frame.Height)}, alpha: 1}
	var groups []covered
	for _, draw := range frame.Draws {
		switch draw.Op {
		case figrender.BeginClip:
			groups = append(groups, state)
			state.bounds = state.bounds.intersect(drawCoverage(draw))
		case figrender.BeginOpacityGroup:
			groups = append(groups, state)
			state.alpha *= float32(draw.ARGB>>24) / 255
		case figrender.BeginEffectGroup:
			groups = append(groups, state)
		case figrender.EndGroup:
			state = groups[len(groups)-1]
			groups = groups[:len(groups)-1]
		case figrender.Image, figrender.Text, figrender.Path, figrender.Rectangle:
			imageData := draw.PaintImage
			if draw.Op == figrender.Image {
				imageData = draw.Encoded
			}
			if len(imageData) == 0 {
				continue
			}
			bounds := state.bounds.intersect(drawCoverage(draw))
			if bounds.minX >= bounds.maxX || bounds.minY >= bounds.maxY ||
				state.alpha*float32(draw.ARGB>>24) < .5 {
				continue
			}
			span := imageSpan{&imageData[0], len(imageData)}
			if !seen[span] {
				seen[span] = true
				value := sha1.Sum(imageData)
				drawn[hex.EncodeToString(value[:])] = true
			}
		}
	}
	missing := make([]nativeAssetInfo, 0)
	for _, asset := range s.assets {
		if asset.Info.Required && !drawn[asset.Info.ImageHash] {
			missing = append(missing, asset.Info)
		}
	}
	return missing
}

type imageCoverage struct {
	minX, minY, maxX, maxY float32
}

func (a imageCoverage) intersect(b imageCoverage) imageCoverage {
	return imageCoverage{
		minX: max(a.minX, b.minX), minY: max(a.minY, b.minY),
		maxX: min(a.maxX, b.maxX), maxY: min(a.maxY, b.maxY),
	}
}

func drawCoverage(draw figrender.Draw) imageCoverage {
	if draw.Width <= 0 || draw.Height <= 0 {
		return imageCoverage{}
	}
	m := draw.Transform
	x0, y0 := m[2], m[5]
	x1, y1 := x0+m[0]*draw.Width, y0+m[3]*draw.Width
	x2, y2 := x0+m[1]*draw.Height, y0+m[4]*draw.Height
	x3, y3 := x1+m[1]*draw.Height, y1+m[4]*draw.Height
	return imageCoverage{
		minX: min(x0, x1, x2, x3), minY: min(y0, y1, y2, y3),
		maxX: max(x0, x1, x2, x3), maxY: max(y0, y1, y2, y3),
	}
}

// Preview pixels have an integral extent, while the scene keeps its uniform
// logical scale. Rounding the two scale factors independently distorts layers.
func previewViewport(bounds figcodec.Bounds, edge int) figpreview.Viewport {
	width, height, scale := scaledDimensions(bounds.Width, bounds.Height, edge)
	if area := float64(width) * float64(height); area > 32_000_000 {
		reduce := math.Sqrt(32_000_000 / area)
		width, height = max(1, int(float64(width)*reduce)), max(1, int(float64(height)*reduce))
		scale *= reduce
	}
	bounds.Width, bounds.Height = float32(float64(width)/scale), float32(float64(height)/scale)
	return figpreview.Viewport{Bounds: bounds, Width: width, Height: height}
}

func scaledDimensions(w, h float32, edge int) (int, int, float64) {
	scale := min(1, float64(edge)/float64(max(w, h)))
	return max(1, int(math.Round(float64(w)*scale))), max(1, int(math.Round(float64(h)*scale))), scale
}

func (s *nativeSession) writeArtifact(name string, maximum int64, write func(io.Writer) error) (Artifact, error) {
	path := filepath.Join(s.spec.OutputDir, name)
	output, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return Artifact{}, err
	}
	digest := sha256.New()
	writer := &nativeArtifactWriter{output: io.MultiWriter(output, digest), remaining: maximum}
	err = errors.Join(write(writer), output.Close())
	if err != nil || writer.remaining == maximum {
		_ = os.Remove(path)
		return Artifact{}, errors.Join(err, ErrProtocol)
	}
	return Artifact{Path: name, SHA256: hex.EncodeToString(digest.Sum(nil)), Size: maximum - writer.remaining}, nil
}

type nativeArtifactWriter struct {
	output    io.Writer
	remaining int64
}

func (w *nativeArtifactWriter) Write(data []byte) (int, error) {
	if int64(len(data)) > w.remaining {
		return 0, errors.New("The canvas artifact exceeds its byte limit.")
	}
	processed, err := w.output.Write(data)
	w.remaining -= int64(processed)
	return processed, err
}
