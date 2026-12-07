package canvas

import (
	"errors"
	"fmt"
	"html"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

type designElement struct {
	tag      string
	props    map[string]any
	children []designElement
	text     string
	static   bool
	// textParts 依次保存每个子元素前的文本和最后一个子元素后的文本。
	textParts []string
}

type designParser struct {
	source string
	pos    int
	items  int
	bad    bool
}

func parseDesignJSX(source string) (designElement, error) {
	if len(source) > 128_000 || !utf8.ValidString(source) {
		return designElement{}, errors.New("Design JSX exceeds its input limit.")
	}
	if strings.Contains(source, "<!--") {
		return designElement{}, errors.New("HTML comments are unavailable in static Design JSX.")
	}
	reader := designParser{source: source}
	reader.trivia()
	returned := false
	if strings.HasPrefix(reader.source[reader.pos:], "return") {
		if reader.identifier() != "return" {
			return designElement{}, reader.invalid()
		}
		returned = true
		start := reader.pos
		reader.trivia()
		if strings.ContainsAny(source[start:reader.pos], "\r\n\u2028\u2029") {
			return designElement{}, reader.invalid()
		}
	}
	depth := 0
	for reader.take("(") {
		depth++
		if !reader.enter(depth) {
			return designElement{}, reader.invalid()
		}
		reader.trivia()
	}
	root, err := reader.element(depth)
	if err != nil {
		return designElement{}, err
	}
	reader.trivia()
	if !returned && depth == 0 && reader.peek() == '<' {
		siblings := designElement{static: true}
		var text strings.Builder
		appendDesignChild(&siblings, root, &text)
		for reader.peek() == '<' {
			child, err := reader.element(1)
			if err != nil {
				return designElement{}, err
			}
			appendDesignChild(&siblings, child, &text)
			reader.trivia()
		}
		root = siblings
	}
	for range depth {
		if !reader.take(")") {
			return designElement{}, reader.invalid()
		}
		reader.trivia()
	}
	if returned && reader.take(";") {
		reader.trivia()
	}
	if reader.bad || reader.pos != len(source) {
		return designElement{}, reader.invalid()
	}
	return root, nil
}

func appendDesignChild(parent *designElement, child designElement, text *strings.Builder) {
	if child.tag != "" {
		parent.textParts = append(parent.textParts, text.String())
		text.Reset()
		parent.children = append(parent.children, child)
		return
	}
	if len(child.children) == 0 {
		text.WriteString(child.text)
		return
	}
	for i, nested := range child.children {
		text.WriteString(child.textParts[i])
		appendDesignChild(parent, nested, text)
	}
	text.WriteString(child.textParts[len(child.children)])
}

func (p *designParser) element(depth int) (designElement, error) {
	if !p.enter(depth) || !p.take("<") {
		return designElement{}, p.invalid()
	}
	node := designElement{static: true, tag: p.identifier()}
	if node.tag == "" && !strings.HasPrefix(p.source[p.pos:], ">") {
		return node, p.invalid()
	}
	node.props = make(map[string]any)
	for {
		p.space()
		if node.tag != "" && p.take("/>") {
			return node, nil
		}
		if p.take(">") {
			return p.content(node, depth+1)
		}
		name := p.identifier()
		if name == "" || node.tag == "" || !p.enter(depth+1) {
			return node, p.invalid()
		}
		if _, exists := node.props[name]; exists {
			return node, fmt.Errorf("Duplicate Design JSX prop %q.", name)
		}
		value, err := p.attribute(depth + 1)
		if err != nil {
			return node, err
		}
		node.props[name] = value
	}
}

func (p *designParser) attribute(depth int) (any, error) {
	p.space()
	if !p.take("=") {
		return true, nil
	}
	p.space()
	switch p.peek() {
	case '"', '\'':
		mark := p.peek()
		p.pos++
		start := p.pos
		end := strings.IndexByte(p.source[start:], mark)
		if end < 0 {
			return nil, p.invalid()
		}
		p.pos += end + 1
		return html.UnescapeString(p.source[start : p.pos-1]), nil
	case '{':
		return p.expression(depth)
	default:
		return nil, p.invalid()
	}
}

func (p *designParser) content(node designElement, depth int) (designElement, error) {
	var text strings.Builder
	for p.pos < len(p.source) {
		if p.take("</") {
			tag := p.identifier()
			p.space()
			if tag != node.tag || !p.take(">") {
				return node, p.invalid()
			}
			if len(node.children) != 0 {
				node.textParts = append(node.textParts, text.String())
				node.text = strings.Join(node.textParts, "")
			} else {
				node.text = text.String()
			}
			return node, nil
		}
		switch p.peek() {
		case '<':
			child, err := p.element(depth)
			if err != nil {
				return node, err
			}
			appendDesignChild(&node, child, &text)
		case '{':
			p.pos++
			p.trivia()
			if p.take("}") {
				continue
			}
			if err := p.childExpression(&node, &text, depth); err != nil {
				return node, err
			}
			p.trivia()
			if !p.take("}") {
				return node, p.invalid()
			}
		default:
			start := p.pos
			for p.pos < len(p.source) && p.peek() != '<' && p.peek() != '{' {
				p.pos++
			}
			text.WriteString(designJSXText(p.source[start:p.pos]))
		}
	}
	return node, p.invalid()
}

func (p *designParser) childExpression(node *designElement, text *strings.Builder, depth int) error {
	p.trivia()
	if !p.enter(depth) {
		return p.invalid()
	}
	switch {
	case p.take("("):
		if err := p.childExpression(node, text, depth+1); err != nil {
			return err
		}
		p.trivia()
		if !p.take(")") {
			return p.invalid()
		}
	case p.take("["):
		for {
			p.trivia()
			if p.take("]") {
				return nil
			}
			if err := p.childExpression(node, text, depth+1); err != nil {
				return err
			}
			p.trivia()
			if p.take("]") {
				return nil
			}
			if !p.take(",") {
				return p.invalid()
			}
		}
	case p.peek() == '<':
		child, err := p.element(depth + 1)
		if err != nil {
			return err
		}
		appendDesignChild(node, child, text)
	default:
		value, err := p.literal(depth)
		if err != nil {
			return err
		}
		switch literal := value.(type) {
		case string:
			text.WriteString(literal)
		case float64:
			if literal == 0 {
				literal = 0
			}
			format := byte('f')
			if math.Abs(literal) >= 1e21 || literal != 0 && math.Abs(literal) < 1e-6 {
				format = 'g'
			}
			number := strconv.FormatFloat(literal, format, -1, 64)
			text.WriteString(strings.Replace(number, "e-0", "e-", 1))
		case bool, nil:
		default:
			return p.invalid()
		}
	}
	return nil
}

// 多行 JSX 文本丢弃缩进与空行，保留同一行和表达式内的明确空格。
func designJSXText(input string) string {
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(input, "\r\n", "\n"), "\r", "\n"), "\n")
	var output []string
	for i, line := range lines {
		line = strings.ReplaceAll(line, "\t", " ")
		if i > 0 {
			line = strings.TrimLeft(line, " ")
		}
		if i+1 < len(lines) {
			line = strings.TrimRight(line, " ")
		}
		if line != "" {
			output = append(output, line)
		}
	}
	return html.UnescapeString(strings.Join(output, " "))
}

func (p *designParser) expression(depth int) (any, error) {
	p.pos++ // 左花括号由调用方确认。
	value, err := p.literal(depth)
	if err != nil {
		return nil, err
	}
	p.trivia()
	if !p.take("}") {
		return nil, p.invalid()
	}
	return value, nil
}

func (p *designParser) literal(depth int) (any, error) {
	p.trivia()
	if !p.enter(depth) {
		return nil, p.invalid()
	}
	switch p.peek() {
	case '"', '\'':
		return p.quoted()
	case '[':
		return p.array(depth + 1)
	case '{':
		return p.object(depth + 1)
	case '(':
		p.pos++
		value, err := p.literal(depth + 1)
		p.trivia()
		if err != nil || !p.take(")") {
			return nil, p.invalid()
		}
		return value, nil
	case '+', '-':
		sign := p.peek()
		p.pos++
		// ++ 和 -- 是更新运算符，不能被解释为嵌套的一元字面量。
		if p.peek() == sign {
			return nil, p.invalid()
		}
		value, err := p.literal(depth + 1)
		number, ok := value.(float64)
		if err != nil || !ok {
			return nil, p.invalid()
		}
		if sign == '-' {
			number = -number
		}
		return number, nil
	case '.', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return p.number()
	default:
		switch p.identifier() {
		case "true":
			return true, nil
		case "false":
			return false, nil
		case "null":
			return nil, nil
		default:
			return nil, p.invalid()
		}
	}
}

func (p *designParser) array(depth int) ([]any, error) {
	p.pos++
	var values []any
	for {
		p.trivia()
		if p.take("]") {
			return values, nil
		}
		value, err := p.literal(depth)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
		p.trivia()
		if p.take("]") {
			return values, nil
		}
		if !p.take(",") {
			return nil, p.invalid()
		}
	}
}

func (p *designParser) object(depth int) (map[string]any, error) {
	p.pos++
	values := make(map[string]any)
	for {
		p.trivia()
		if p.take("}") {
			return values, nil
		}
		key := ""
		if p.peek() == '"' || p.peek() == '\'' {
			var err error
			key, err = p.quoted()
			if err != nil {
				return nil, err
			}
		} else {
			key = p.identifier()
		}
		p.trivia()
		if key == "" || key == "__proto__" || key == "constructor" || key == "prototype" || !p.take(":") {
			return nil, p.invalid()
		}
		if _, exists := values[key]; exists {
			return nil, p.invalid()
		}
		value, err := p.literal(depth)
		if err != nil {
			return nil, err
		}
		values[key] = value
		p.trivia()
		if p.take("}") {
			return values, nil
		}
		if !p.take(",") {
			return nil, p.invalid()
		}
	}
}

func (p *designParser) quoted() (string, error) {
	quote := p.peek()
	p.pos++
	var value strings.Builder
	for p.pos < len(p.source) {
		switch p.peek() {
		case quote:
			p.pos++
			return value.String(), nil
		case '\r', '\n':
			return "", p.invalid()
		case '\\':
			p.pos++
			char, include, err := p.stringEscape()
			if err != nil {
				return "", err
			}
			if include {
				value.WriteRune(char)
			}
		default:
			r, size := utf8.DecodeRuneInString(p.source[p.pos:])
			value.WriteRune(r)
			p.pos += size
		}
	}
	return "", p.invalid()
}

func (p *designParser) stringEscape() (rune, bool, error) {
	if p.pos == len(p.source) {
		return 0, false, p.invalid()
	}
	r, n := utf8.DecodeRuneInString(p.source[p.pos:])
	p.pos += n
	switch r {
	case '\r':
		p.take("\n")
		return 0, false, nil
	case '\n', '\u2028', '\u2029':
		return 0, false, nil
	case 'n':
		r = '\n'
	case 'r':
		r = '\r'
	case 't':
		r = '\t'
	case 'b':
		r = '\b'
	case 'v':
		r = '\v'
	case 'f':
		r = '\f'
	case '0':
		if p.peek() >= '0' && p.peek() <= '9' {
			return 0, false, p.invalid()
		}
		r = 0
	case '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return 0, false, p.invalid()
	case 'x', 'u':
		digits := 2
		if r == 'u' {
			digits = 4
		}
		if r == 'u' && p.take("{") {
			start := p.pos
			for p.pos-start < 6 && strings.ContainsRune("0123456789abcdefABCDEF", rune(p.peek())) {
				p.pos++
			}
			digits = p.pos - start
			p.pos = start
			var err error
			r, err = p.hexEscape(digits)
			if err != nil || r > utf8.MaxRune || utf16.IsSurrogate(r) || !p.take("}") {
				return 0, false, p.invalid()
			}
		} else {
			var err error
			r, err = p.hexEscape(digits)
			if err != nil {
				return 0, false, err
			}
			if r >= 0xD800 && r <= 0xDBFF && p.take("\\u") {
				low, err := p.hexEscape(4)
				if err != nil || low < 0xDC00 || low > 0xDFFF {
					return 0, false, p.invalid()
				}
				r = utf16.DecodeRune(r, low)
			}
			if utf16.IsSurrogate(r) {
				return 0, false, p.invalid()
			}
		}
	}
	return r, true, nil
}

func (p *designParser) hexEscape(digits int) (rune, error) {
	if digits < 1 || len(p.source)-p.pos < digits {
		return 0, p.invalid()
	}
	number, err := strconv.ParseUint(p.source[p.pos:p.pos+digits], 16, 32)
	if err != nil {
		return 0, p.invalid()
	}
	p.pos += digits
	return rune(number), nil
}

func (p *designParser) number() (float64, error) {
	start := p.pos
	for p.pos < len(p.source) && strings.ContainsRune("0123456789abcdefABCDEFxXoObB_.", rune(p.peek())) {
		previous := p.peek()
		p.pos++
		if (previous == 'e' || previous == 'E') && (p.peek() == '+' || p.peek() == '-') {
			p.pos++
		}
	}
	token := p.source[start:p.pos]
	var number float64
	var err error
	if len(token) > 2 && token[0] == '0' && strings.ContainsRune("xXoObB", rune(token[1])) {
		var integer uint64
		integer, err = strconv.ParseUint(token, 0, 64)
		number = float64(integer)
	} else {
		number, err = strconv.ParseFloat(token, 64)
	}
	if err != nil || math.IsInf(number, 0) || math.IsNaN(number) {
		return 0, p.invalid()
	}
	return number, nil
}

func (p *designParser) identifier() string {
	start := p.pos
	for p.pos < len(p.source) {
		b := p.peek()
		word := b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b == '_' || b == '$'
		if !word && (p.pos == start || b < '0' || b > '9') {
			break
		}
		p.pos++
	}
	return p.source[start:p.pos]
}

func (p *designParser) enter(depth int) bool {
	p.items++
	return depth <= 64 && p.items <= 20_000
}

func (p *designParser) peek() byte {
	if p.pos == len(p.source) {
		return 0
	}
	return p.source[p.pos]
}

func (p *designParser) take(prefix string) bool {
	if strings.HasPrefix(p.source[p.pos:], prefix) {
		p.pos += len(prefix)
		return true
	}
	return false
}

func (p *designParser) space() {
	for {
		switch p.peek() {
		case ' ', '\t', '\n', '\r':
			p.pos++
		default:
			return
		}
	}
}

func (p *designParser) trivia() {
	for {
		p.space()
		switch {
		case p.take("/*"):
			end := strings.Index(p.source[p.pos:], "*/")
			if end < 0 {
				p.bad = true
				return
			}
			p.pos += end + 2
		case p.take("//"):
			for p.pos < len(p.source) && p.peek() != '\r' && p.peek() != '\n' {
				p.pos++
			}
		default:
			return
		}
	}
}

func (p *designParser) invalid() error {
	return fmt.Errorf("Invalid static Design JSX at byte %d. Use native elements and literal values.", p.pos+1)
}
