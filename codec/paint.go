package codec

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"slices"
	"strings"

	_ "golang.org/x/image/webp"

	"github.com/godeps/gofig/codec/kiwi"
)

const maxImageBytes = 64 << 20

// Paint 是原生记录的一条填充。未知效果的类型名会保留供预览器判断。
type Paint struct {
	Kind                       string
	Color                      Color
	Opacity                    float32
	Visible                    bool
	HasOpacity                 bool
	ImageHash                  string
	ImageMode                  string
	ImageTransform             *[6]float32
	ImageRotation              float32
	ImageScale                 float32
	ImageFilter                bool
	ImageColorManaged          bool
	ImageAdjustments           ImageAdjustments
	BlendMode                  string
	Gradient                   *Gradient
	Bound                      bool
	ColorBinding               *ResourceRef
	OtherBinding               bool
	StopBindings               bool
	PatternSource              *ID
	PatternScale               *float32
	PatternSpacing             *float32
	PatternSpacingVector       *PaintVector
	PatternTileType            string
	PatternVerticalAlignment   string
	PatternHorizontalAlignment string
	NoiseType                  string
	NoiseDensity               *float32
	NoiseSize                  *PaintVector
	CustomEffectID             *ID
	imagePayload               string
}

// PaintVector 保存颜料 schema 中的二维参数。
type PaintVector struct {
	X float32 `json:"x"`
	Y float32 `json:"y"`
}

// MaskSourcePaint 使用发布版画布合成蒙版时采用的纯色透明度。
// 归档显式记录颜料透明度时，该值替代颜色的 alpha。
func (p Paint) MaskSourcePaint() Paint {
	if p.Kind == "SOLID" && p.HasOpacity {
		p.Color.A = 1
	}
	return p
}

// CheckImagePaint 校验原生绘制能使用的静态归档图片和取样参数。
func CheckImagePaint(paint Paint) error {
	if paint.imagePayload != "" {
		return fmt.Errorf("图片填充字段 %q 需要额外的渲染能力", paint.imagePayload)
	}
	if paint.ImageHash == "" {
		return fmt.Errorf("图片填充缺少 image.hash 资源标识")
	}
	if paint.ImageAdjustments != (ImageAdjustments{}) {
		if _, err := paint.ImageAdjustments.record(); err != nil {
			return err
		}
	}
	switch paint.ImageMode {
	case "FILL", "CROP", "FIT", "TILE":
	default:
		return fmt.Errorf("图片填充模式 %q", paint.ImageMode)
	}
	if !finite(paint.ImageRotation) || !finite(paint.ImageScale) || paint.ImageScale < 0 {
		return fmt.Errorf("图片填充的旋转或缩放无效")
	}
	if crop := paint.ImageTransform; crop != nil {
		if paint.ImageMode != "CROP" || slices.ContainsFunc(crop[:], func(value float32) bool { return !finite(value) }) ||
			float64(crop[0])*float64(crop[4]) == float64(crop[1])*float64(crop[3]) {
			return fmt.Errorf("图片填充的裁切变换无效")
		}
	}
	return nil
}

// RGBKey 将纯色匹配到 8 位 RGB 通道。
func RGBKey(color Color) [3]byte {
	var key [3]byte
	for i, value := range [...]float32{color.R, color.G, color.B} {
		key[i] = byte(math.Round(float64(min(max(0, value), 1) * 255)))
	}
	return key
}

// PaintCount 是单个颜色的填充和描边替换次数。
type PaintCount struct {
	Fills, Strokes int
}

// ReplaceSolidColors 同时替换图层的匹配纯色，保留原来 alpha、描边几何和其他颜料编码。
func (d *Document) ReplaceSolidColors(ctx context.Context, id ID, replacements map[[3]byte]Color) (map[[3]byte]PaintCount, error) {
	return NewStyleResolver(d).ReplaceSolidColors(ctx, id, replacements)
}

// ReplaceSolidColors 替换有效颜色。使用共享样式的图层单独保存修改，样式定义保持原样。
func (r *StyleResolver) ReplaceSolidColors(ctx context.Context, id ID, replacements map[[3]byte]Color) (map[[3]byte]PaintCount, error) {
	d := r.document
	node := d.mutableNode(id)
	if node == nil {
		return nil, errors.New("FIG 图层不存在")
	}
	counts := make(map[[3]byte]PaintCount)
	patch := make(map[string][]byte)
	raw := d.records[node.recordIndex]
	for _, fields := range [...]paintFields{fillFields, strokeFields} {
		source, key, err := r.paintSource(ctx, id, fields)
		if err != nil {
			return nil, err
		}
		encoded, err := lookupField(ctx, d.node, d.records[d.nodeRef(source).recordIndex], key)
		if err != nil {
			return nil, err
		}
		if encoded == nil {
			continue
		}
		records, changed, err := recolorPaints(ctx, d.node.Field(key), encoded, replacements, counts, fields == strokeFields)
		if err != nil {
			return nil, err
		}
		if !changed {
			continue
		}
		patch[fields.value], err = d.node.Field(fields.value).EncodeRecords(records)
		if err != nil {
			return nil, err
		}
		if source != id || key != fields.value {
			patch[fields.reference] = nil
		}
	}
	if len(patch) == 0 {
		return counts, nil
	}
	patched, err := d.node.Rewrite(ctx, raw, patch)
	if err != nil {
		return nil, err
	}
	d.records[node.recordIndex] = patched
	d.edited = true
	return counts, nil
}

func recolorPaints(ctx context.Context, field *kiwi.Field, raw []byte, replacements map[[3]byte]Color,
	counts map[[3]byte]PaintCount, stroke bool) ([][]byte, bool, error) {
	var records [][]byte
	changed := false
	err := field.VisitRecords(ctx, raw, func(def *kiwi.Definition, encoded []byte) error {
		paint, err := readPaint(ctx, def, encoded)
		if err != nil {
			return err
		}
		key := RGBKey(paint.Color)
		color, matches := replacements[key]
		if !matches || paint.Kind != "SOLID" || paint.Bound {
			records = append(records, encoded)
			return nil
		}
		color.A = paint.Color.A
		if !validColor(color) || def.Field("color") == nil {
			return errors.New("FIG 填充颜色无法安全替换")
		}
		value := map[string]any{"r": color.R, "g": color.G, "b": color.B, "a": color.A}
		colorBytes, err := def.Field("color").EncodeValue(ctx, value)
		if err != nil {
			return err
		}
		next, err := def.Rewrite(ctx, encoded, map[string][]byte{"color": colorBytes})
		if err != nil {
			return err
		}
		count := counts[key]
		if stroke {
			count.Strokes++
		} else {
			count.Fills++
		}
		counts[key] = count
		records = append(records, next)
		changed = true
		return nil
	})
	return records, changed, err
}

// SetSolidFill 设置单个原生纯色填充。
func (d *Document) SetSolidFill(ctx context.Context, id ID, color Color) error {
	node := d.mutableNode(id)
	if node == nil || !validColor(color) {
		return errors.New("FIG 图层或填充无效")
	}
	return d.setFillPaints(ctx, node, []any{literalSolidPaint(color)})
}

// 纯色的透明度写入颜料 opacity，和 Figma 插件 API 创建的颜料一致。
func literalSolidPaint(color Color) map[string]any {
	opacity := color.A
	color.A = 1
	paint := solidPaint(color)
	paint["opacity"] = opacity
	return paint
}

func (d *Document) setFillPaints(ctx context.Context, node *Node, paints []any) error {
	affectsShape := d.changesBooleanFill(ctx, node)
	values := map[string]any{"fillPaints": paints}
	if d.node.Field(fillFields.reference) != nil {
		values[fillFields.reference] = nil
	}
	var booleanRoots []*Node
	if affectsShape {
		booleanRoots = d.booleanPaintRoots(ctx, node, false)
		if err := d.checkPlacedBooleanEdits(ctx, booleanRoots...); err != nil {
			return err
		}
	}
	textFields, err := d.textFillUpdates(ctx, node)
	if err != nil {
		return err
	}
	patched, err := d.encodePatch(ctx, node, values, textFields)
	if err != nil {
		return err
	}
	d.records[node.recordIndex], d.edited = patched, true
	for _, root := range booleanRoots {
		d.invalidateBooleansFrom(root)
	}
	return nil
}

// SetSolidStroke 替换描边的颜色，并保留未指定的描边几何。
func (d *Document) SetSolidStroke(ctx context.Context, id ID, color Color, weight *float32, align *string) error {
	return d.SetStroke(ctx, id, StrokeChange{Color: &color, Weight: weight, Align: align})
}

// Fills 返回原生图层的填充顺序。
func (d *Document) Fills(ctx context.Context, id ID) ([]Paint, error) {
	return d.paints(ctx, id, "fillPaints")
}

// Strokes 返回原生图层的描边颜色。
func (d *Document) Strokes(ctx context.Context, id ID) ([]Paint, error) {
	return d.paints(ctx, id, "strokePaints")
}

// DecodePaintPayload 以文档的 schema 读取文字样式等嵌套记录中的颜料值。
func (d *Document) DecodePaintPayload(ctx context.Context, value []any) ([]Paint, error) {
	field := d.node.Field("fillPaints")
	if field == nil {
		return nil, errors.New("FIG schema 未定义颜料")
	}
	encoded, err := field.EncodeValue(ctx, value)
	if err != nil {
		return nil, err
	}
	return readPaints(ctx, field, encoded)
}

func (d *Document) paints(ctx context.Context, id ID, key string) ([]Paint, error) {
	var paints []Paint
	err := d.VisitFields(ctx, id, func(field *kiwi.Field, raw []byte) error {
		if field.Name != key {
			return nil
		}
		var err error
		paints, err = readPaints(ctx, field, raw)
		return err
	})
	return paints, err
}

func readPaints(ctx context.Context, field *kiwi.Field, raw []byte) ([]Paint, error) {
	paints := make([]Paint, 0)
	err := field.VisitRecords(ctx, raw, func(def *kiwi.Definition, raw []byte) error {
		paint, err := readPaint(ctx, def, raw)
		if err != nil {
			return err
		}
		paints = append(paints, paint)
		return nil
	})
	return paints, err
}

type imageSource struct {
	archive *Archive
	assets  map[string][]byte
}

func (d *Document) imageSource() imageSource {
	return imageSource{archive: d.archive, assets: d.assets}
}

// ImageIDs 返回归档中可单独发布的图片身份。
func (d *Document) ImageIDs() []string { return d.imageSource().ImageIDs() }

func (d imageSource) ImageIDs() []string {
	ids := make(map[string]bool)
	if d.archive != nil {
		for name := range d.archive.members {
			if id, found := strings.CutPrefix(name, "images/"); found && id != "" && !strings.HasSuffix(id, "/") {
				ids[id] = true
			}
		}
	}
	for name := range d.assets {
		ids[strings.TrimPrefix(name, "images/")] = true
	}
	result := make([]string, 0, len(ids))
	for id := range ids {
		result = append(result, id)
	}
	slices.Sort(result)
	return result
}

// Image 返回图层使用的归档图片。
func (d *Document) Image(ctx context.Context, hash string) ([]byte, error) {
	return d.imageSource().Image(ctx, hash)
}

func (d imageSource) Image(ctx context.Context, hash string) ([]byte, error) {
	if hash == "" || len(hash) > 256 || strings.ContainsAny(hash, "/\\\x00") || hash == "." || hash == ".." {
		return nil, errors.New("无效的 FIG 图片标识")
	}
	name := "images/" + hash
	if data := d.assets[name]; data != nil {
		return bytes.Clone(data), nil
	}
	if d.archive == nil || d.archive.members[name] == nil {
		return nil, fmt.Errorf("FIG 缺少图片 %q", hash)
	}
	if d.archive.members[name].UncompressedSize64 > maxImageBytes {
		return nil, errors.New("FIG 图片超过读取上限")
	}
	return d.archive.ReadMember(ctx, name)
}

func (d *Document) imageFill(ctx context.Context, data []byte) (map[string]any, string, error) {
	if len(data) > maxImageBytes {
		return nil, "", errors.New("FIG 图片超过写入上限")
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width <= 0 || config.Height <= 0 || int64(config.Width)*int64(config.Height) > 32<<20 {
		return nil, "", errors.New("FIG 图片格式或像素数量无效")
	}
	// Figma 本地归档以原图字节的 SHA-1 标识填充。碰撞时比较字节并拒绝覆盖。
	hash := sha1.Sum(data)
	name := "images/" + hex.EncodeToString(hash[:])
	existing := d.assets[name]
	if existing == nil && d.archive != nil {
		existing, err = d.archive.ReadMember(ctx, name)
		if err != nil {
			return nil, "", err
		}
	}
	if existing != nil {
		if !bytes.Equal(existing, data) {
			return nil, "", errors.New("FIG 图片标识与已有内容冲突")
		}
		name = ""
	}
	fields := map[string]any{
		"type": "IMAGE", "image": map[string]any{"hash": hash[:]}, "imageScaleMode": "FILL",
		"opacity": float32(1), "visible": true,
		"originalImageWidth": uint32(config.Width), "originalImageHeight": uint32(config.Height),
	}
	return fields, name, nil
}

func readPaint(ctx context.Context, def *kiwi.Definition, raw []byte) (Paint, error) {
	paint := Paint{Opacity: 1, Visible: true, Color: Color{A: 1}, BlendMode: "NORMAL"}
	var matrix *[6]float32
	var stops []ColorStop
	var stopField *kiwi.Field
	var stopData []byte
	var hasModernFilter bool
	err := def.Visit(ctx, raw, func(field *kiwi.Field, raw []byte) error {
		var err error
		switch field.Name {
		case "type":
			paint.Kind, err = readPaintEnum(ctx, field, raw)
		case "color":
			paint.Color, err = readColor(ctx, field, raw)
		case "opacity":
			paint.Opacity, err = readScalar[float32](ctx, field, raw)
			paint.HasOpacity = err == nil
		case "visible":
			paint.Visible, err = readScalar[bool](ctx, field, raw)
		case "image":
			var unsupported string
			paint.ImageHash, unsupported, err = readImageReference(ctx, field, raw)
			if unsupported != "" {
				paint.imagePayload = unsupported
			}
		case "imageShouldColorManage":
			paint.ImageColorManaged, err = readScalar[bool](ctx, field, raw)
		case "animationFrame":
			frame, readErr := readScalar[uint32](ctx, field, raw)
			if frame != 0 {
				paint.imagePayload = field.Name
			}
			err = readErr
		case "imageScaleMode":
			paint.ImageMode, err = readPaintEnum(ctx, field, raw)
		case "blendMode":
			paint.BlendMode, err = readPaintEnum(ctx, field, raw)
		case "stops":
			stops, err = readColorStops(ctx, field, raw)
		case "transform":
			m, readErr := readMatrix(ctx, field, raw)
			matrix, err = &m, readErr
		case "rotation":
			paint.ImageRotation, err = readScalar[float32](ctx, field, raw)
		case "scale":
			value, readErr := readScalar[float32](ctx, field, raw)
			paint.PatternScale, paint.ImageScale, err = &value, value, readErr
		case "sourceNodeId":
			value, readErr := readID(ctx, field, raw)
			paint.PatternSource, err = &value, readErr
		case "spacing":
			value, readErr := readScalar[float32](ctx, field, raw)
			paint.PatternSpacing, err = &value, readErr
		case "patternSpacing":
			value, readErr := readPaintVector(ctx, field, raw)
			paint.PatternSpacingVector, err = &value, readErr
		case "patternTileType":
			paint.PatternTileType, err = readPaintEnum(ctx, field, raw)
		case "verticalAlignment":
			paint.PatternVerticalAlignment, err = readPaintEnum(ctx, field, raw)
		case "horizontalAlignment":
			paint.PatternHorizontalAlignment, err = readPaintEnum(ctx, field, raw)
		case "noiseType":
			paint.NoiseType, err = readPaintEnum(ctx, field, raw)
		case "density":
			value, readErr := readScalar[float32](ctx, field, raw)
			paint.NoiseDensity, err = &value, readErr
		case "noiseSize":
			value, readErr := readPaintVector(ctx, field, raw)
			paint.NoiseSize, err = &value, readErr
		case "customEffectId":
			paint.CustomEffectID, err = readPaintCustomEffect(ctx, field, raw)
		case "filterColorAdjust", "paintFilter":
			if itemIsModern := field.Name == "paintFilter"; itemIsModern || !hasModernFilter {
				paint.ImageAdjustments, err = readImageAdjustments(ctx, field, raw)
				hasModernFilter = itemIsModern
			}
		case "colorVar":
			value, readErr := readVariableValue(ctx, field, raw)
			paint.ColorBinding, err = value.Alias, readErr
			paint.Bound = true
			paint.OtherBinding = paint.OtherBinding || value.Type != "ALIAS" || value.Value != nil ||
				value.resolvedType != "" && value.resolvedType != "COLOR"
		case "stopsVar":
			stopField, stopData = field, raw
		case "opacityVar", "imageVar", "componentPropAssignments":
			paint.Bound = true
			paint.OtherBinding = true
		case "imageThumbnail", "originalImageWidth", "originalImageHeight", "id", "altText", "thumbHash", "thumbHashBase64":
			// 缩略图和描述信息不改变原图的引用或取样坐标。
		default:
			paint.imagePayload = field.Name
		}
		return err
	})
	if err != nil {
		return Paint{}, err
	}
	if stopField != nil {
		variableStops, err := readVariableStops(ctx, stopField, stopData, stops)
		if err != nil {
			return Paint{}, err
		}
		if len(variableStops) != 0 {
			if !strings.HasPrefix(paint.Kind, "GRADIENT_") || len(variableStops) < 2 ||
				len(stops) != 0 && len(stops) != len(variableStops) {
				return Paint{}, fmt.Errorf("渐变变量锚点与原始锚点不匹配")
			}
			for i, stop := range variableStops {
				if len(stops) != 0 && stops[i].Position != stop.Position {
					return Paint{}, fmt.Errorf("渐变变量锚点与原始锚点位置不匹配")
				}
				paint.StopBindings = paint.StopBindings || stop.Binding != nil
			}
			stops = variableStops
			paint.Bound = paint.Bound || paint.StopBindings
		}
	}
	paint.ImageFilter = paint.ImageAdjustments != (ImageAdjustments{})
	if strings.HasPrefix(paint.Kind, "GRADIENT_") {
		paint.Gradient = &Gradient{Transform: [6]float32{1, 0, 0, 0, 1, 0}, Stops: stops}
		if matrix != nil {
			paint.Gradient.Transform = *matrix
		}
	}
	if paint.Kind == "IMAGE" {
		switch paint.ImageMode {
		case "STRETCH", "CROP":
			paint.ImageMode, paint.ImageTransform = "CROP", matrix
		case "":
			paint.ImageMode = "FILL"
		}
	}
	if paint.Kind != "IMAGE" {
		paint.ImageScale = 0
	}
	if paint.Kind != "PATTERN" {
		paint.PatternScale = nil
	}
	return paint, err
}

func readPaintVector(ctx context.Context, field *kiwi.Field, raw []byte) (PaintVector, error) {
	var vector PaintVector
	err := visitRecord(ctx, field, raw, func(item *kiwi.Field, raw []byte) error {
		var target *float32
		switch item.Name {
		case "x":
			target = &vector.X
		case "y":
			target = &vector.Y
		default:
			return nil
		}
		value, err := readScalar[float32](ctx, item, raw)
		*target = value
		return err
	})
	return vector, err
}

func readPaintCustomEffect(ctx context.Context, field *kiwi.Field, raw []byte) (*ID, error) {
	var result *ID
	err := visitRecord(ctx, field, raw, func(item *kiwi.Field, raw []byte) error {
		if item.Name != "guid" {
			return nil
		}
		id, err := readID(ctx, item, raw)
		result = &id
		return err
	})
	return result, err
}

func readPaintEnum(ctx context.Context, field *kiwi.Field, raw []byte) (string, error) {
	value, err := readScalar[kiwi.EnumValue](ctx, field, raw)
	if err == nil && value.Name == "" {
		return fmt.Sprintf("#%d", value.ID), nil
	}
	return value.Name, err
}

func readColor(ctx context.Context, field *kiwi.Field, raw []byte) (Color, error) {
	var color Color
	err := visitRecord(ctx, field, raw, func(field *kiwi.Field, raw []byte) error {
		var err error
		switch field.Name {
		case "r":
			color.R, err = readScalar[float32](ctx, field, raw)
		case "g":
			color.G, err = readScalar[float32](ctx, field, raw)
		case "b":
			color.B, err = readScalar[float32](ctx, field, raw)
		case "a":
			color.A, err = readScalar[float32](ctx, field, raw)
		}
		return err
	})
	return color, err
}

func readImageHash(ctx context.Context, field *kiwi.Field, raw []byte) (string, error) {
	hash, _, err := readImageReference(ctx, field, raw)
	return hash, err
}

func readImageReference(ctx context.Context, field *kiwi.Field, raw []byte) (string, string, error) {
	var hash string
	var unsupported string
	err := visitRecord(ctx, field, raw, func(field *kiwi.Field, raw []byte) error {
		switch field.Name {
		case "hash":
			value, err := readScalar[[]byte](ctx, field, raw)
			hash = hex.EncodeToString(value)
			return err
		case "name":
		default:
			unsupported = "image." + field.Name
		}
		return nil
	})
	return hash, unsupported, err
}
