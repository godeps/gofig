package canvas

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"

	"strconv"
	"strings"
	"unicode"
)

type arithmeticResult struct {
	Expr   string   `json:"expr"`
	Result *float64 `json:"result,omitempty"`
	Error  string   `json:"error,omitempty"`
}

func nativeCalculate(arguments jsontext.Value) (Reply, error) {
	var input struct {
		Expr string `json:"expr"`
	}
	if err := readNativeArgs(arguments, &input); err != nil {
		return Reply{}, err
	}

	expressions := []string{input.Expr}
	if strings.HasPrefix(strings.TrimSpace(input.Expr), "[") {
		var parts []jsontext.Value
		if err := json.Unmarshal([]byte(input.Expr), &parts); err == nil {
			expressions = make([]string, len(parts))
			for i, part := range parts {
				if part.Kind() != '"' || json.Unmarshal(part, &expressions[i]) != nil {
					return marshalNativeReply(arithmeticResult{Expr: input.Expr, Error: "A JSON array of expressions must contain only strings"})
				}
			}
		}
	}

	if len(expressions) == 1 {
		return marshalNativeReply(calculateExpression(expressions[0]))
	}
	results := make([]arithmeticResult, 0, len(expressions))
	for _, expression := range expressions {
		results = append(results, calculateExpression(expression))
	}
	return marshalNativeReply(map[string]any{"results": results})
}

func calculateExpression(source string) arithmeticResult {

	if strings.TrimSpace(source) == "" {
		return arithmeticResult{Expr: source, Error: "Expression is empty"}
	}
	reader := designParser{source: strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, source)}
	value, err := calculation(&reader, 1, 0)
	reader.space()
	switch {
	case err != nil:
		return arithmeticResult{Expr: source, Error: err.Error()}
	case reader.pos != len(source):
		return arithmeticResult{Expr: source, Error: "Unexpected data after arithmetic expression."}
	case math.IsNaN(value) || math.IsInf(value, 0):
		message := "NaN"
		if math.IsInf(value, 1) {
			message = "Infinity"
		} else if math.IsInf(value, -1) {
			message = "-Infinity"
		}
		return arithmeticResult{Expr: source, Error: "Produced " + message}
	default:
		return arithmeticResult{Expr: source, Result: &value}
	}
}

func calculation(p *designParser, lowest, depth int) (float64, error) {
	if depth > 2048 {
		return 0, errors.New("Expression nesting exceeds its limit.")
	}
	left, err := operand(p, depth+1)
	if err != nil {
		return 0, err
	}
	for {
		p.space()
		op, priority := binaryOperator(p.source[p.pos:])
		if priority < lowest {
			return left, nil
		}
		p.pos += len(op)
		next := priority + 1
		if op == "**" {
			next = priority
		}
		right, err := calculation(p, next, depth+1)
		if err != nil {
			return 0, err
		}
		switch op {
		case "+":
			left += right
		case "-":
			left -= right
		case "*":
			left *= right
		case "/":
			left /= right
		case "%":
			left = math.Mod(left, right)
		case "**":
			left = jsPower(left, right)
		}
	}
}

func binaryOperator(source string) (string, int) {
	if strings.HasPrefix(source, "**") {
		return "**", 3
	}
	if source != "" {
		switch source[0] {
		case '*', '/', '%':
			return source[:1], 2
		case '+', '-':
			return source[:1], 1
		}
	}
	return "", 0
}

func operand(p *designParser, depth int) (float64, error) {
	p.space()
	switch p.peek() {
	case '+', '-':
		op := p.peek()
		p.pos++
		value, err := calculation(p, 4, depth)
		if op == '-' {
			value = -value
		}
		return value, err
	case '(':
		p.pos++
		value, err := calculation(p, 1, depth)
		p.space()
		if err != nil {
			return 0, err
		}
		if !p.take(")") {
			return 0, errors.New("Arithmetic parentheses do not match.")
		}
		return value, nil
	case '.', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return decimal(p)
	default:
		name := p.identifier()
		p.space()
		if name == "" || !p.take("(") {
			return 0, errors.New("Expected a number or math function.")
		}
		return arithmeticFunction(p, name, depth)
	}
}

func decimal(p *designParser) (float64, error) {
	start := p.pos
	digits(p)
	if p.take(".") {
		digits(p)
	}
	if p.take("e") || p.take("E") {
		if p.peek() == '+' || p.peek() == '-' {
			p.pos++
		}
		digits(p)
	}
	return strconv.ParseFloat(p.source[start:p.pos], 64)
}

func digits(p *designParser) {
	for b := p.peek(); b >= '0' && b <= '9'; b = p.peek() {
		p.pos++
	}
}

func arithmeticFunction(p *designParser, name string, depth int) (float64, error) {
	var args []float64
	for {
		value, err := calculation(p, 1, depth)
		if err != nil {
			return 0, err
		}
		args = append(args, value)
		p.space()
		if p.take(")") {
			break
		}
		if !p.take(",") {
			return 0, errors.New("Expected a comma or closing parenthesis.")
		}
	}
	switch name {
	case "min", "max":
		combine := math.Min
		if name == "max" {
			combine = math.Max
		}
		value := args[0]
		for _, arg := range args[1:] {
			if math.IsNaN(value) || math.IsNaN(arg) {
				return math.NaN(), nil
			}
			value = combine(value, arg)
		}
		return value, nil
	case "pow":
		if len(args) == 2 {
			return jsPower(args[0], args[1]), nil
		}
	case "floor", "ceil", "round", "abs", "sqrt":
		if len(args) != 1 {
			break
		}
		switch name {
		case "floor":
			return math.Floor(args[0]), nil
		case "ceil":
			return math.Ceil(args[0]), nil
		case "round":
			whole, fraction := math.Modf(args[0])
			if fraction >= .5 {
				return whole + 1, nil
			}
			if fraction < -.5 {
				return whole - 1, nil
			}
			return whole, nil
		case "abs":
			return math.Abs(args[0]), nil
		case "sqrt":
			return math.Sqrt(args[0]), nil
		}
	default:
		return 0, fmt.Errorf("Unknown math function %q.", name)
	}
	return 0, fmt.Errorf("Invalid number of arguments for %q.", name)
}

// ECMAScript 对绝对值为 1 的底数和无穷大的指数返回 NaN。
func jsPower(base, exponent float64) float64 {
	if math.Abs(base) == 1 && (math.IsNaN(exponent) || math.IsInf(exponent, 0)) {
		return math.NaN()
	}
	return math.Pow(base, exponent)
}
