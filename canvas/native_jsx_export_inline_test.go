package canvas

import (
	"reflect"
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestNativeGetJSXRichParagraphRoundTrip(t *testing.T) {
	s := inlineTestSession(t)
	source := `<Text name="Rich" font="DejaVu Sans" size={18} w={330} h={120} textAutoResize="none">
		<Paragraph list="ordered" spacing={8} indent={12}>Start <Span weight="bold" color="#e34" size={26}>😀{ "\u003cb>bold\u003c/b>" }</Span></Paragraph>
		<Paragraph list="unordered" level={2} listSpacing={4}><Span italic letterSpacing="5%" textDecoration="underline"
			textDecorationStyle="wavy" textDecorationColor="#123456" textDecorationSkipInk={false}
			href="https://example.org/">Words</Span></Paragraph>
		<Paragraph spacing={0}>End</Paragraph>
	</Text>`
	original := renderInlineTest(t, s, map[string]string{"jsx": source})
	s.doc, s.layout = writeReopenNativeJSXTest(t, s.doc), nil
	reply := readNativeJSXTest(t, s, original.String())
	if strings.Contains(reply.JSX, "<b>") {
		t.Fatalf("文本标记未转义: %s", reply.JSX)
	}
	element, err := parseDesignJSX(reply.JSX)
	if err != nil || len(element.children) != 3 || element.children[0].tag != "Paragraph" ||
		len(element.children[0].children) != 1 || element.children[0].children[0].tag != "Span" {
		t.Fatalf("导出缺少分段样式: %s / %v", reply.JSX, err)
	}
	cloned := renderInlineTest(t, s, map[string]string{"jsx": reply.JSX})
	s.doc, s.layout = writeReopenNativeJSXTest(t, s.doc), nil
	a, _ := s.doc.Node(original)
	b, _ := s.doc.Node(cloned)
	textA, _, err := s.doc.TextData(t.Context(), original)
	if err != nil {
		t.Fatal(err)
	}
	textB, _, err := s.doc.TextData(t.Context(), cloned)
	if err != nil {
		t.Fatal(err)
	}
	if a.Text != b.Text || !strings.Contains(a.Text, "😀<b>bold</b>") ||
		!reflect.DeepEqual(figcodec.TextStyleRanges(a.Text, textA), figcodec.TextStyleRanges(b.Text, textB)) ||
		!reflect.DeepEqual(figcodec.TextStyleTable(textA), figcodec.TextStyleTable(textB)) ||
		!reflect.DeepEqual(textA["lines"], textB["lines"]) {
		t.Fatalf("重新导入改变了字符或段落覆盖:\n%s\n%v\n%v", reply.JSX, textA, textB)
	}
}
