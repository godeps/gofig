//go:build gofig_native && cgo

package render

/*
#cgo CXXFLAGS: -std=c++20
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"
	"unsafe"
)

// Renderer 是加载了发行字体的原生画布渲染上下文。
type Renderer struct {
	mu      sync.Mutex
	native  *C.PeekRenderer
	emoji   map[string][]byte
	scratch nativeScratch
}

// NewRenderer 创建渲染上下文并加载指定字体。
func NewRenderer(files []string) (*Renderer, error) {
	if len(files) == 0 || len(files) > 512 {
		return nil, errors.New("FIG 渲染字体清单无效")
	}
	var paths []byte
	spans := make([]C.PeekSpan, len(files))
	for i, path := range files {
		if !filepath.IsAbs(path) || len(path) > 4096 || strings.ContainsRune(path, 0) {
			return nil, errors.New("FIG 渲染字体路径无效")
		}
		spans[i] = C.PeekSpan{offset: C.uint32_t(len(paths)), size: C.uint32_t(len(path))}
		paths = append(paths, path...)
	}
	native := C.peek_renderer_create(unsafe.SliceData(spans), C.size_t(len(spans)),
		(*C.char)(unsafe.Pointer(unsafe.SliceData(paths))), C.size_t(len(paths)))
	if native == nil {
		return nil, errors.New("加载 FIG 渲染字体失败")
	}
	return &Renderer{native: native}, nil
}

// HasFontFamily reports whether the offline collection really contains this named family.
func (r *Renderer) HasFontFamily(family string) bool {
	if r == nil || family == "" || len(family) > 256 || strings.ContainsRune(family, 0) {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	f := C.CString(family)
	defer C.free(unsafe.Pointer(f))
	return C.peek_has_font_family(r.native, f) != 0
}

// UnderlineMetrics returns the archived face's default underline top and thickness, in em.
func (r *Renderer) UnderlineMetrics(family string, weight int, italic bool) (float32, float32, bool) {
	if r == nil || family == "" || strings.ContainsRune(family, 0) || len(family) > 256 {
		return 0, 0, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	face := C.CString(family)
	defer C.free(unsafe.Pointer(face))
	var top, thickness C.float
	var slant C.uint8_t
	if italic {
		slant = 1
	}
	ok := C.peek_underline_metrics(r.native, face, C.int(weight), slant, &top, &thickness)
	return float32(top), float32(thickness), ok != 0
}

// EmojiImage draws the complete Unicode sequence in the offline color face.
func (r *Renderer) EmojiImage(ctx context.Context, text string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r == nil || text == "" || len(text) > 128 || !utf8.ValidString(text) {
		return nil, errors.New("表情字形或离线渲染器无效")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.native == nil {
		return nil, ErrUnavailable
	}
	if data := r.emoji[text]; data != nil {
		return data, nil
	}
	var out C.PeekPNG
	switch C.peek_emoji_image(r.native, (*C.char)(unsafe.Pointer(unsafe.StringData(text))), C.size_t(len(text)), &out) {
	case 1:
	case -1:
		return nil, errors.New("离线字体清单缺少 Noto Color Emoji")
	case -2:
		return nil, errors.New("Noto Color Emoji 缺少此序列的完整字形")
	case -3:
		return nil, errors.New("Noto Color Emoji 的字形进位无效")
	default:
		return nil, errors.New("表情图片渲染失败")
	}
	defer C.free(unsafe.Pointer(out.data))
	data := C.GoBytes(unsafe.Pointer(out.data), C.int(out.size))
	if len(r.emoji) >= 512 {
		clear(r.emoji)
	}
	if r.emoji == nil {
		r.emoji = make(map[string][]byte)
	}
	r.emoji[text] = data
	return data, nil
}

// Close 释放画布渲染资源。
func (r *Renderer) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	C.peek_renderer_close(r.native)
	r.native = nil
	r.emoji = nil
	r.scratch = nativeScratch{}
}

// PNG 渲染一帧预览。
func (r *Renderer) PNG(ctx context.Context, frame Frame) ([]byte, error) {
	return r.Raster(ctx, frame, FormatPNG)
}

// ReviewPNG renders the page with the same two-pass sampling as the browser editor.
func (r *Renderer) ReviewPNG(ctx context.Context, frame Frame) ([]byte, error) {
	return r.ExportRaster(ctx, frame, FormatPNG)
}

// ExportRaster 使用与 TS 导出一致的两倍采样和线性降采样。
func (r *Renderer) ExportRaster(ctx context.Context, frame Frame, format RasterFormat) ([]byte, error) {
	return r.raster(ctx, frame, format, true)
}

// Raster 渲染一帧并使用指定格式编码。
func (r *Renderer) Raster(ctx context.Context, frame Frame, format RasterFormat) ([]byte, error) {
	return r.raster(ctx, frame, format, false)
}

func (r *Renderer) raster(ctx context.Context, frame Frame, format RasterFormat, review bool) ([]byte, error) {
	if format < FormatPNG || format > FormatReferenceJPEG {
		return nil, errors.New("FIG 预览编码格式无效")
	}
	sampling, err := frame.rasterSampling(ctx, review)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.native == nil {
		return nil, ErrUnavailable
	}
	draws, buffer, stops := r.scratch.encode(frame)
	defer r.scratch.trim()
	var result C.PeekPNG
	ok := C.peek_render_raster(r.native, C.uint32_t(format), C.int(sampling), C.int(frame.Width), C.int(frame.Height), C.uint32_t(frame.BackgroundARGB),
		unsafe.SliceData(draws), C.size_t(len(draws)), (*C.uint8_t)(unsafe.Pointer(unsafe.SliceData(buffer))),
		C.size_t(len(buffer)), unsafe.SliceData(stops), C.size_t(len(stops)), &result)
	defer C.free(unsafe.Pointer(result.data))
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if ok != 1 || result.size == 0 || result.size > 80<<20 {
		return nil, errors.New("FIG 原生绘制失败")
	}
	return C.GoBytes(unsafe.Pointer(result.data), C.int(result.size)), nil
}

// nativeScratch holds only scalar C structs and encoded byte storage. The
// renderer mutex protects it until C returns. Every call re-encodes the
// current frame; no rendered content or source graph is cached.
type nativeScratch struct {
	draws  []C.PeekDraw
	buffer []byte
	stops  []C.PeekColorStop
}

func (s *nativeScratch) trim() {
	// Bound retained capacity to a few MiB; unusually large frames release
	// their scratch rather than permanently growing a long-lived renderer.
	if cap(s.draws) > 4096 {
		s.draws = nil
	}
	if cap(s.buffer) > 2<<20 {
		s.buffer = nil
	}
	if cap(s.stops) > 8192 {
		s.stops = nil
	}
}
func encodeFrame(frame Frame) ([]C.PeekDraw, []byte, []C.PeekColorStop) {
	var s nativeScratch
	return s.encode(frame)
}
func (s *nativeScratch) encode(frame Frame) ([]C.PeekDraw, []byte, []C.PeekColorStop) {
	flat, patterns := flattenNativeDraws(frame.Draws)
	buffer := s.buffer[:0]
	spans := make(map[encodedSpan]C.PeekSpan)
	encoded := func(bytes []byte) C.PeekSpan {
		if len(bytes) == 0 {
			return C.PeekSpan{}
		}
		key := sourceSpan(bytes)
		if span, found := spans[key]; found {
			return span
		}
		span := C.PeekSpan{offset: C.uint32_t(len(buffer)), size: C.uint32_t(len(bytes))}
		buffer = append(buffer, bytes...)
		spans[key] = span
		return span
	}
	stops := s.stops[:0]
	if cap(s.draws) < len(flat) {
		s.draws = make([]C.PeekDraw, len(flat))
	}
	draws := s.draws[:len(flat)]
	clear(draws)
	for i, draw := range flat {
		item := &draws[i]
		item.op = C.uint32_t(draw.Op)
		item.decoration_paint = nativeDecorationPaint(draw.DecorationPaint)
		if r := draw.DecorationBounds; r != nil {
			item.has_decoration_bounds = 1
			for i, value := range *r {
				item.decoration_bounds[i] = C.float(value)
			}
		}
		if n := draw.Noise; n != nil {
			for i, v := range n.Color {
				item.noise_color[i] = C.float(v)
			}
			item.noise_density = C.float(n.Density)
			item.noise_step = C.double(draw.noiseStep())
		}
		item.paint_blend = C.uint32_t(draw.Blend)
		item.mask_layer = C.uint32_t(draw.MaskLayer)
		for axis, coordinate := range draw.Transform {
			item.transform[axis] = C.float(coordinate)
		}
		item.width, item.height, item.radius = C.float(draw.Width), C.float(draw.Height), C.float(draw.Radius)
		item.corner_smoothing = C.float(draw.CornerSmoothing)
		if draw.IndependentCorners {
			item.independent_corners = 1
			for i, radius := range draw.CornerRadii {
				item.corner_radii[i] = C.float(radius)
			}
		}
		if arc := draw.Arc; arc != nil {
			item.has_arc = 1
			item.arc_start, item.arc_end, item.arc_inner = C.float(arc.Start), C.float(arc.End), C.float(arc.Inner)
		}
		item.stroke_width = C.float(draw.StrokeWidth)
		switch draw.StrokeAlign {
		case "INSIDE":
			item.stroke_align = 1
		case "OUTSIDE":
			item.stroke_align = 2
		}
		switch draw.StrokeCap {
		case "ROUND":
			item.stroke_cap = 1
		case "SQUARE":
			item.stroke_cap = 2
		}
		switch draw.StrokeJoin {
		case "ROUND":
			item.stroke_join = 1
		case "BEVEL":
			item.stroke_join = 2
		}
		if draw.StrokeMiterLimit != nil {
			item.has_stroke_miter_limit = 1
			item.stroke_miter_limit = C.float(*draw.StrokeMiterLimit)
		}
		if len(draw.StrokeDashes) != 0 {
			item.stroke_dashes = C.PeekSpan{offset: C.uint32_t(len(buffer)), size: C.uint32_t(4 * len(draw.StrokeDashes))}
			for _, interval := range draw.StrokeDashes {
				buffer = binary.LittleEndian.AppendUint32(buffer, math.Float32bits(interval))
			}
		}
		for i, radius := range draw.StrokeRadii {
			item.stroke_radii[i] = C.float(radius)
		}
		if draw.StrokeSides != nil {
			item.has_stroke_sides = 1
			for i, width := range *draw.StrokeSides {
				item.stroke_sides[i] = C.float(width)
			}
		}
		if draw.FittedLine {
			item.fitted_line = 1
		}
		item.argb = C.uint32_t(draw.ARGB)
		if effect := draw.Effect; effect != nil {
			item.effect_mode = C.uint32_t(effect.Mode)
			for i, value := range effect.Color {
				item.effect_color[i] = C.float(value)
			}
			item.effect_sigma = C.float(effect.Sigma)
			item.effect_x, item.effect_y, item.effect_spread = C.float(effect.X), C.float(effect.Y), C.float(effect.Spread)
			item.effect_outset, item.effect_inset = C.float(effect.Outset), C.float(effect.Inset)
			if effect.Oval {
				item.effect_oval = 1
			}
			if effect.Ring {
				item.effect_ring = 1
			}
			if effect.Knockout {
				item.effect_knockout = 1
			}
			if effect.Isolated {
				item.effect_isolated = 1
			}
		}
		if gradient := draw.Gradient; gradient != nil {
			item.gradient = C.uint32_t(gradient.Kind)
			for i, value := range gradient.Transform {
				item.gradient_matrix[i] = C.float(value)
			}
			item.gradient_stops = C.PeekSpan{offset: C.uint32_t(len(stops)), size: C.uint32_t(len(gradient.Stops))}
			for _, stop := range gradient.Stops {
				stops = append(stops, C.PeekColorStop{position: C.float(stop.Position), argb: C.uint32_t(stop.ARGB)})
			}
		}
		if pattern := draw.Pattern; pattern != nil {
			item.has_pattern = 1
			item.pattern_width, item.pattern_height = C.float(pattern.Width), C.float(pattern.Height)
			item.pattern_draws = C.PeekSpan{
				offset: C.uint32_t(patterns[i].offset),
				size:   C.uint32_t(patterns[i].size),
			}
		}
		item.paint_image = encoded(draw.PaintImage)
		if draw.Op == Image || len(draw.PaintImage) != 0 {
			item.image_fit, item.image_rotation, item.image_scale = C.uint32_t(draw.ImageFit), C.float(draw.ImageTurn), C.float(draw.ImageScale)
			if draw.ImageOval {
				item.image_oval = 1
			}
			if draw.ImageColorManaged {
				item.image_color_managed = 1
			}
			if draw.ImageGrayscale {
				item.image_grayscale = 1
			}
			if draw.ImageCrop != nil {
				item.image_crop = 1
				for i, value := range *draw.ImageCrop {
					item.image_matrix[i] = C.float(value)
				}
			}
		}
		switch draw.Op {
		case Path, BeginClip, BackdropBlur:
			if draw.ClipOval {
				item.image_oval = 1
			}
			item.payload = encoded(draw.Encoded)
			if draw.EvenOdd {
				item.even_odd = 1
			}
			if draw.HardCoverage {
				item.hard_coverage = 1
			}
			if draw.ClipOutside {
				item.clip_outside = 1
			}
		case Image:
			item.payload = encoded(draw.Encoded)
		case Text:
			item.payload = C.PeekSpan{offset: C.uint32_t(len(buffer)), size: C.uint32_t(len(draw.Characters))}
			buffer = append(buffer, draw.Characters...)
			item.family = appendTextString(&buffer, draw.FontFamily)
			item.named_postscript = appendTextString(&buffer, draw.NamedPostScript)
			item.font_features = appendFontFeatures(&buffer, draw.FontFeatures)
			item.font_axes = appendFontAxes(&buffer, draw.FontAxes)
			if draw.DetachedOpticalSize {
				item.detached_optical = 1
			}
			if len(draw.TextRuns) != 0 {
				item.text_runs = appendTextRuns(&buffer, draw.TextRuns)
			}
			if len(draw.LineOffsets) != 0 {
				item.line_offsets = C.PeekSpan{offset: C.uint32_t(len(buffer)), size: C.uint32_t(4 * len(draw.LineOffsets))}
				for _, offset := range draw.LineOffsets {
					buffer = binary.LittleEndian.AppendUint32(buffer, math.Float32bits(offset))
				}
			}
			item.font_size, item.font_weight = C.float(draw.FontSize), C.uint16_t(draw.FontWeight)
			item.line_height, item.letter_spacing = C.float(draw.LineHeight), C.float(draw.LetterSpacing)
			item.paragraph_spacing, item.paragraph_indent = C.float(draw.ParagraphSpacing), C.float(draw.ParagraphIndent)
			if draw.FontItalic {
				item.font_italic = 1
			}
			if draw.TextRTL {
				item.text_rtl = 1
			}
			switch draw.TextAlign {
			case "CENTER":
				item.text_align = 1
			case "RIGHT":
				item.text_align = 2
			case "JUSTIFIED":
				item.text_align = 3
			}
			switch draw.TextValign {
			case "CENTER":
				item.text_valign = 1
			case "BOTTOM":
				item.text_valign = 2
			}
			item.decoration = textDecoration(draw.Decoration)
			if draw.Truncate {
				item.truncate = 1
			}
			item.max_lines = C.int32_t(draw.MaxLines)
		}
	}
	s.draws, s.buffer, s.stops = draws, buffer, stops
	return draws, buffer, stops
}

type nativePatternSpan struct {
	offset int
	size   int
}

func flattenNativeDraws(input []Draw) ([]Draw, []nativePatternSpan) {
	if !slices.ContainsFunc(input, func(d Draw) bool { return d.Pattern != nil }) {
		return input, nil
	}
	draws := make([]Draw, 0, len(input))
	patterns := make([]nativePatternSpan, 0, len(input))
	var appendRange func([]Draw)
	appendRange = func(source []Draw) {
		for _, draw := range source {
			index := len(draws)
			draws = append(draws, draw)
			patterns = append(patterns, nativePatternSpan{})
			if draw.Pattern == nil {
				continue
			}
			start := len(draws)
			appendRange(draw.Pattern.Draws)
			patterns[index] = nativePatternSpan{offset: start, size: len(draws) - start}
		}
	}
	appendRange(input)
	return draws, patterns
}

func appendTextString(buffer *[]byte, value string) C.PeekSpan {
	span := C.PeekSpan{offset: C.uint32_t(len(*buffer)), size: C.uint32_t(len(value))}
	*buffer = append(*buffer, value...)
	return span
}

func appendFontFeatures(buffer *[]byte, features []FontFeature) C.PeekSpan {
	span := C.PeekSpan{offset: C.uint32_t(len(*buffer)), size: C.uint32_t(5 * len(features))}
	for _, feature := range features {
		*buffer = append(*buffer, strings.ToLower(feature.Tag)...)
		var value byte
		if feature.Enabled {
			value = 1
		}
		*buffer = append(*buffer, value)
	}
	return span
}

func appendFontAxes(buffer *[]byte, axes []FontAxis) C.PeekSpan {
	span := C.PeekSpan{offset: C.uint32_t(len(*buffer)), size: C.uint32_t(8 * len(axes))}
	for _, axis := range axes {
		*buffer = binary.LittleEndian.AppendUint32(*buffer, axis.Tag)
		*buffer = binary.LittleEndian.AppendUint32(*buffer, math.Float32bits(axis.Value))
	}
	return span
}

func nativeDecorationPaint(p DecorationPaint) C.PeekDecoration {
	var v C.PeekDecoration
	switch p.Style {
	case "DOTTED":
		v.pattern = 1
	case "WAVY":
		v.pattern = 2
	}
	v.color, v.thickness, v.offset = C.uint32_t(p.Color), C.float(p.Thickness), C.float(p.Offset)
	if p.Continuous {
		v.continuous = 1
	}
	if p.HasColor {
		v.has_color = 1
	}
	if p.HasOffset {
		v.has_offset = 1
	}
	if p.HasThickness {
		v.has_thickness = 1
	}
	return v
}

func textDecoration(name string) C.uint8_t {
	switch name {
	case "UNDERLINE":
		return 1
	case "STRIKETHROUGH":
		return 2
	default:
		return 0
	}
}

func appendTextRuns(buffer *[]byte, input []TextRun) C.PeekSpan {
	runs := make([]C.PeekTextRun, len(input))
	for i, run := range input {
		item := &runs[i]
		item.family = appendTextString(buffer, run.FontFamily)
		item.named_postscript = appendTextString(buffer, run.NamedPostScript)
		item.font_features = appendFontFeatures(buffer, run.FontFeatures)
		item.font_axes = appendFontAxes(buffer, run.FontAxes)
		if run.DetachedOpticalSize {
			item.detached_optical = 1
		}
		item.end, item.argb = C.uint32_t(run.End), C.uint32_t(run.ARGB)
		item.font_size, item.font_weight = C.float(run.FontSize), C.uint16_t(run.FontWeight)
		item.line_height, item.letter_spacing = C.float(run.LineHeight), C.float(run.LetterSpacing)
		item.decoration = textDecoration(run.Decoration)
		item.decoration_paint = nativeDecorationPaint(run.DecorationPaint)
		if run.FontItalic {
			item.font_italic = 1
		}
	}
	size := len(runs) * int(C.sizeof_PeekTextRun)
	span := C.PeekSpan{offset: C.uint32_t(len(*buffer)), size: C.uint32_t(size)}
	// 两端共用 bridge.h，C++ 先复制记录以避免未对齐访问。
	*buffer = append(*buffer, unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(runs))), size)...)
	return span
}

// MeasureText 使用实际渲染字体测量一行文本。字体或字形缺失时返回 false。
func (r *Renderer) MeasureText(ctx context.Context, draw Draw) (float32, float32, bool) {
	return r.MeasureTextBox(ctx, draw, 1e6)
}

// MeasureTextBox 测量指定宽度内的排版结果。字体或字形缺失时返回 false。
func (r *Renderer) MeasureTextBox(ctx context.Context, draw Draw, maxWidth float32) (float32, float32, bool) {
	m, ok := r.measureParagraph(ctx, draw, maxWidth, false)
	return m.Width, m.Height, ok
}

// MeasureParagraph 返回列表段落的逐行度量，用于行预算和标记定位。
func (r *Renderer) MeasureParagraph(ctx context.Context, draw Draw, width float32) (ParagraphMetrics, bool) {
	return r.measureParagraph(ctx, draw, width, true)
}

func (r *Renderer) measureParagraph(ctx context.Context, draw Draw, maxWidth float32, withLines bool) (ParagraphMetrics, bool) {
	if draw.Op != Text || !validDraw(draw) || !finite(maxWidth) || maxWidth <= 0 || maxWidth > 1e6 {
		return ParagraphMetrics{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.native == nil || ctx.Err() != nil {
		return ParagraphMetrics{}, false
	}
	draws, buffer, _ := r.scratch.encode(Frame{Draws: []Draw{draw}})
	defer r.scratch.trim()
	var m C.PeekTextMetrics
	var collect C.int
	if withLines {
		collect = 1
	}
	ok := C.peek_measure_text(r.native, &draws[0], (*C.uint8_t)(unsafe.Pointer(unsafe.SliceData(buffer))),
		C.size_t(len(buffer)), C.float(maxWidth), &m, collect)
	if m.lines != nil {
		defer C.free(unsafe.Pointer(m.lines))
	}
	if ok != 1 || ctx.Err() != nil {
		return ParagraphMetrics{}, false
	}
	metrics := ParagraphMetrics{
		Width: float32(m.width), Height: float32(m.height),
		DigitAdvance: float32(m.digit_advance), Truncated: m.truncated != 0,
	}
	if m.line_count != 0 {
		metrics.Lines = make([]ParagraphLine, int(m.line_count))
		for i, line := range unsafe.Slice(m.lines, int(m.line_count)) {
			metrics.Lines[i] = ParagraphLine{
				Start: int(line.start), End: int(line.end),
				Left: float32(line.left), Width: float32(line.width),
				Baseline: float32(line.baseline), Descent: float32(line.descent),
				BoxHeight: float32(line.box_height), BoxAscent: float32(line.box_ascent),
				GlyphX: float32(line.glyph_x), GlyphY: float32(line.glyph_y), HasGlyph: line.has_glyph != 0,
			}
		}
	}
	return metrics, true
}

// MeasureFlex 对一组子项运行原生自动布局，返回容器的内容尺寸。
func MeasureFlex(ctx context.Context, frame FlexFrame, items []FlexItem) (Layout, []Layout, error) {
	if err := ctx.Err(); err != nil {
		return Layout{}, nil, err
	}
	if err := frame.validate(items); err != nil {
		return Layout{}, nil, err
	}
	input := C.PeekFlexFrame{
		direction: C.uint32_t(frame.Direction),
		width:     C.float(frame.Width), height: C.float(frame.Height), gap: C.float(frame.Gap),
		cross_gap: C.float(frame.CrossGap),
		limits:    nativeFlexLimits(frame.Limits),
	}
	switch frame.Justify {
	case "CENTER":
		input.justify = 1
	case "MAX":
		input.justify = 2
	case "SPACE_BETWEEN":
		input.justify = 3
	case "SPACE_EVENLY":
		input.justify = 4
	}
	switch frame.Align {
	case "CENTER":
		input.align = 1
	case "MAX":
		input.align = 2
	case "STRETCH":
		input.align = 3
	case "BASELINE":
		input.align = 4
	}
	if frame.HugWidth {
		input.hug_width = 1
	}
	if frame.HugHeight {
		input.hug_height = 1
	}
	if frame.DistributeLines {
		input.distribute_lines = 1
	}
	if frame.Wrap {
		input.wrap = 1
	}
	if frame.RTL {
		input.rtl = 1
	}
	for i, padding := range frame.Padding {
		input.padding[i] = C.float(padding)
	}
	children := make([]C.PeekFlexItem, len(items))
	for i, item := range items {
		children[i] = C.PeekFlexItem{
			width: C.float(item.Width), height: C.float(item.Height), grow: C.float(item.Grow),
			aspect_ratio: C.float(item.AspectRatio), limits: nativeFlexLimits(item.Limits),
		}
		if item.AutoWidth {
			children[i].auto_width = 1
		}
		if item.AutoHeight {
			children[i].auto_height = 1
		}
		switch item.AlignSelf {
		case "MIN":
			children[i].align_self = 1
		case "CENTER":
			children[i].align_self = 2
		case "MAX":
			children[i].align_self = 3
		case "STRETCH":
			children[i].align_self = 4
		case "BASELINE":
			children[i].align_self = 5
		}
		if item.Stretch {
			children[i].stretch = 1
		}
	}
	positions := make([]C.PeekLayout, len(children))
	var root C.PeekLayout
	ok := C.peek_calculate_flex(&input, unsafe.SliceData(children), C.size_t(len(children)), &root, unsafe.SliceData(positions))
	if err := ctx.Err(); err != nil {
		return Layout{}, nil, err
	}
	if ok != 1 {
		return Layout{}, nil, errors.New("FIG 原生自动布局失败")
	}
	result := make([]Layout, len(positions))
	for i, position := range positions {
		result[i] = Layout{X: float32(position.x), Y: float32(position.y),
			Width: float32(position.width), Height: float32(position.height)}
	}
	return Layout{X: float32(root.x), Y: float32(root.y), Width: float32(root.width), Height: float32(root.height)}, result, nil
}

func nativeFlexLimits(l FlexLimits) C.PeekFlexLimits {
	dimension := func(value *float32) C.float {
		if value != nil {
			return C.float(*value)
		}
		return C.float(math.NaN())
	}
	return C.PeekFlexLimits{
		min_width: dimension(l.MinWidth), min_height: dimension(l.MinHeight),
		max_width: dimension(l.MaxWidth), max_height: dimension(l.MaxHeight),
	}
}
