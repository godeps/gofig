package canvas

import (
	"errors"
	"strings"
	"unicode/utf16"

	figcodec "github.com/godeps/gofig/codec"
)

func (s *nativeSession) designLayerBindings(doc *figcodec.Document, spec *figcodec.LayerSpec, props map[string]any) error {
	if raw := props["mode"]; raw != nil {
		modes, ok := raw.([]any)
		if !ok || len(modes) != 0 {
			return errors.New("Design JSX mode requires mode helpers or an empty array.")
		}
	}
	record, _ := props["bind"].(map[string]any)
	bindings := make(map[string]string, len(record))
	for field, raw := range record {
		if id, ok := raw.(string); ok {
			bindings[field] = id
		}
	}
	if len(bindings) == 0 {
		return nil
	}
	styles := s.designStyles
	if styles == nil {
		styles = figcodec.NewStyleResolver(doc)
	}
	variables, err := styles.Variables(s.ctx, nil)
	if err != nil {
		return err
	}
	return variables.PrepareLayerBindings(s.ctx, spec, bindings)
}

// 绑定文本沿用 JSX 的字符索引，裁去超出新文字的范围并保持代理对完整。
func (text *designInlineText) fitBoundText(characters string) {
	boundaries := make([]int, figcodec.TextUTF16Length(characters)+1)
	var offset int
	for _, char := range characters {
		width := utf16.RuneLen(char)
		for index := 1; index <= width; index++ {
			boundaries[offset+index] = offset + width
		}
		offset += width
	}
	runs := text.runs[:0]
	for _, run := range text.runs {
		run.Start, run.End = boundaries[min(run.Start, offset)], boundaries[min(run.End, offset)]
		if run.Start < run.End {
			runs = append(runs, run)
		}
	}
	text.runs = runs
	if len(text.paragraphs) != 0 {
		count := strings.Count(characters, "\n") + 1
		text.paragraphs = text.paragraphs[:min(count, len(text.paragraphs))]
		text.paragraphs = append(text.paragraphs, make([]figcodec.InlineTextParagraph, count-len(text.paragraphs))...)
	}
}
