package codec

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

// SupportsTextCase 表示可由原生段落实际排版的 FIG 整层大小写模式。
func SupportsTextCase(mode string) bool {
	switch mode {
	case "", "ORIGINAL", "UPPER", "LOWER", "TITLE":
		return true
	default:
		return false
	}
}

// DisplayText 按设计稿的显示规则转换文本，同时保留底层字符供编辑和保存。
func (n Node) DisplayText() string {
	return DisplayTextCase(n.Text, n.TextFormat.Case, false)
}

// DisplayTextCase 应用指定大小写，continuesWord 表示片段从已有词中开始。
func DisplayTextCase(text, mode string, continuesWord bool) string {
	switch mode {
	case "UPPER":
		return cases.Upper(language.Und).String(text)
	case "LOWER":
		return cases.Lower(language.Und).String(text)
	case "TITLE":
		if continuesWord {
			end := strings.IndexFunc(text, func(r rune) bool { return !textWordRune(r) })
			if end < 0 {
				return cases.Lower(language.Und).String(text)
			}
			return cases.Lower(language.Und).String(text[:end]) + titleCaseText(text[end:])
		}
		return titleCaseText(text)
	default:
		return text
	}
}

// TextContinuesWord 报告 UTF-8 字节位置之前是否是词的一部分。
func TextContinuesWord(text string, start int) bool {
	before, _ := utf8.DecodeLastRuneInString(text[:start])
	return textWordRune(before)
}

func textWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsNumber(r)
}

// 与场景图一致，每个词从字母或数字开始，后续可包含组合标记。
func titleCaseText(text string) string {
	upper, lower := cases.Upper(language.Und), cases.Lower(language.Und)
	var out strings.Builder
	out.Grow(len(text))
	for len(text) > 0 {
		first, size := utf8.DecodeRuneInString(text)
		if !unicode.IsLetter(first) && !unicode.IsNumber(first) {
			out.WriteString(text[:size])
			text = text[size:]
			continue
		}
		out.WriteString(upper.String(text[:size]))
		text = text[size:]
		end := strings.IndexFunc(text, func(r rune) bool {
			return !textWordRune(r)
		})
		if end < 0 {
			end = len(text)
		}
		out.WriteString(lower.String(text[:end]))
		text = text[end:]
	}
	return out.String()
}
