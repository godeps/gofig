package canvas

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	figcodec "github.com/godeps/gofig/codec"
	figpreview "github.com/godeps/gofig/preview"
)

func (s *nativeSession) textLayer(spec *figcodec.LayerSpec, props map[string]any, children string, static, autoParent bool) error {
	spec.Text = children
	switch {
	case children == "" && props["markdown"] == true:
		spec.Text, _ = props["text"].(string)
	case children == "":
		for _, key := range []string{"text", "characters", "content", "label", "value", "title"} {
			if raw := props[key]; raw != nil {
				text, ok := raw.(string)
				if !ok {
					return fmt.Errorf("Design JSX %s requires a string.", key)
				}
				spec.Text = text
				break
			}
		}
	}
	spec.FontFamily, spec.FontStyle, spec.FontSize = s.backend.Font, "Regular", 16
	if static {
		spec.FontFamily, spec.FontSize = "Inter", 14
	}
	if font, found, err := optionalString(props, "font"); err != nil {
		return err
	} else if found {
		spec.FontFamily = font
	}
	if size, found, err := optionalNumber(props, "size"); err != nil {
		return err
	} else if found {
		spec.FontSize = size
	}
	if weight := props["weight"]; weight != nil {
		style, err := textWeight(weight)
		if err != nil {
			return err
		}
		spec.FontStyle = style
	}
	if italic, err := designBool(props, "italic"); err != nil {
		return err
	} else if italic != nil && *italic {
		if spec.FontStyle == "Regular" {
			spec.FontStyle = "Italic"
		} else {
			spec.FontStyle += " Italic"
		}
	}
	if err := textDesignFormat(spec, props, static, autoParent); err != nil {
		return err
	}
	if err := s.designLayerTextDetails(&spec.Typography, props); err != nil {
		return err
	}
	if spec.Bounds.Height == 0 && props["h"] == nil {
		spec.Bounds.Height = spec.Typography.LineHeight.Pixels(spec.FontSize)
		if spec.Bounds.Height <= 0 {
			spec.Bounds.Height = spec.FontSize * 1.3
		}
	}
	return nil
}

func (s *nativeSession) addMarkdownDesignText(doc *figcodec.Document, spec figcodec.LayerSpec) (figcodec.ID, error) {
	base := figcodec.Node{FontFamily: spec.FontFamily, FontStyle: spec.FontStyle, FontSize: spec.FontSize}
	content := readNativeMarkdown(withoutSharedMarkdownIndent(spec.Text), base)
	spec.Text = content.text.String()
	return s.addInlineText(doc, spec, content)
}

// 去掉模板各行共有的缩进，同时保留嵌套列表等内容的相对缩进。
func withoutSharedMarkdownIndent(source string) string {
	lines := strings.Split(source, "\n")
	shared := len(source)
	for _, line := range lines {
		trimmed := strings.TrimLeftFunc(line, func(r rune) bool {
			// 按 JavaScript trimStart 的空白字符集合计算。
			return r == '\uFEFF' || r != '\u0085' && unicode.IsSpace(r)
		})
		if trimmed != "" {
			shared = min(shared, utf8.RuneCountInString(line[:len(line)-len(trimmed)]))
		}
	}
	if shared == len(source) {
		return ""
	}
	if shared == 0 {
		return source
	}
	for i, line := range lines {
		for range shared {
			if line == "" {
				break
			}
			_, size := utf8.DecodeRuneInString(line)
			line = line[size:]
		}
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}

func textWeight(weight any) (string, error) {
	var name string
	switch value := weight.(type) {
	case float64:
		name = strconv.FormatFloat(value, 'f', -1, 64)
	case string:
		name = strings.ToLower(value)
	default:
		return "", errors.New("Unsupported text weight.")
	}
	switch name {
	case "thin", "100":
		return "Thin", nil
	case "extralight", "200":
		return "ExtraLight", nil
	case "light", "300":
		return "Light", nil
	case "normal", "regular", "400":
		return "Regular", nil
	case "medium", "500":
		return "Medium", nil
	case "semibold", "600":
		return "SemiBold", nil
	case "bold", "700":
		return "Bold", nil
	case "extrabold", "800":
		return "ExtraBold", nil
	case "black", "900":
		return "Black", nil
	default:
		return "", errors.New("Unsupported text weight.")
	}
}

func textDesignFormat(spec *figcodec.LayerSpec, props map[string]any, static, autoParent bool) error {
	style := &spec.Typography
	format := &style.Format
	var err error
	format.AutoResize, err = designEnum(props, "textAutoResize", "NONE", "WIDTH", "WIDTH_AND_HEIGHT", "HEIGHT", "TRUNCATE")
	if err != nil {
		return err
	}
	if format.AutoResize == "WIDTH" {
		format.AutoResize = "WIDTH_AND_HEIGHT"
	}
	if format.AutoResize == "" && static {
		format.AutoResize = "WIDTH_AND_HEIGHT"
		if props["w"] != nil || autoParent && spec.Layout.Grow > 0 {
			format.AutoResize = "HEIGHT"
		}
	}
	if format.Horizontal, err = designEnum(props, "textAlign", "LEFT", "CENTER", "RIGHT", "JUSTIFIED", "LEFT_ALIGN", "CENTER_ALIGN", "RIGHT_ALIGN"); err != nil {
		return err
	}
	format.Horizontal = strings.TrimSuffix(format.Horizontal, "_ALIGN")
	if format.Vertical, err = designEnum(props, "textAlignVertical", "TOP", "CENTER", "BOTTOM"); err != nil {
		return err
	}
	if format.Direction, err = designEnum(props, "dir", "LTR", "RTL", "AUTO"); err != nil {
		return err
	}
	if format.Decoration, err = designEnum(props, "textDecoration", "NONE", "UNDERLINE", "STRIKETHROUGH"); err != nil {
		return err
	}
	if format.Case, err = designEnum(props, "textCase", "ORIGINAL", "UPPER", "LOWER", "TITLE"); err != nil {
		return err
	}
	if maxLines, found := props["maxLines"]; found {
		lines, ok := maxLines.(float64)
		if !ok || lines < 0 || lines > 1_000_000 || lines != float64(int32(lines)) {
			return errors.New("Design JSX maxLines must be a nonnegative integer.")
		}
		format.MaxLines, format.Truncate = int32(lines), true
	}
	if truncate, err := designBool(props, "truncate"); err != nil {
		return err
	} else if truncate != nil && *truncate {
		format.Truncate = true
	}
	if style.LineHeight, err = designTextLength(props, "lineHeight"); err != nil {
		return err
	}
	if style.LetterSpacing, err = designTextLength(props, "letterSpacing"); err != nil {
		return err
	}
	for key, target := range map[string]**float32{
		"paragraphSpacing": &style.ParagraphSpacing, "paragraphIndent": &style.Indent, "listSpacing": &style.ListSpacing,
	} {
		if *target, err = designNumberPointer(props, key); err != nil {
			return err
		}
	}
	if mode, err := designEnum(props, "fontOpticalSizing", "AUTO", "NONE"); err != nil {
		return err
	} else if mode == "NONE" {
		style.DetachedOpticalSize = true
	}
	if raw, found := props["fontFeatures"]; found {
		features, ok := raw.(map[string]any)
		if !ok {
			return errors.New("Design JSX fontFeatures requires an object of boolean OpenType settings.")
		}
		for name, raw := range features {
			value, ok := raw.(bool)
			if !ok || len(name) != 4 {
				return fmt.Errorf("Invalid OpenType feature %q.", name)
			}
			style.Features = append(style.Features, figcodec.FontFeature{Tag: strings.ToUpper(name), Enabled: value})
		}
	}
	return nil
}

func designTextLength(props map[string]any, key string) (figcodec.TextLength, error) {
	raw := props[key]
	if raw == nil || key == "lineHeight" && raw == "auto" {
		return figcodec.TextLength{}, nil
	}
	if value, ok := raw.(string); ok {
		if number, percent := strings.CutSuffix(strings.TrimSpace(value), "%"); percent {
			if magnitude, err := strconv.ParseFloat(number, 64); err == nil && magnitude >= -10_000_000 && magnitude <= 10_000_000 {
				return figcodec.TextLength{Value: float32(magnitude), Unit: "PERCENT"}, nil
			}
		}
		return figcodec.TextLength{}, fmt.Errorf("Design JSX %s requires pixels or a percent string.", key)
	}
	value, _, err := optionalNumber(props, key)
	return figcodec.TextLength{Value: value, Unit: "PIXELS"}, err
}

func (s *nativeSession) measureDesignText(doc *figcodec.Document, id figcodec.ID) error {
	if s.backend.Renderer == nil {
		return nil
	}
	node, _ := doc.Node(id)
	// 新建时可用基础字体估算自动尺寸。预览仍要求能忠实绘制原生排版。
	measured, err := figpreview.MeasureTextSize(s.ctx, s.backend.Renderer, node)
	if err != nil {
		return err
	}
	if measured.Width == node.Width && measured.Height == node.Height {
		return nil
	}
	return s.placeDesignLayer(doc, node, measured.Width, measured.Height, nil, nil)
}
