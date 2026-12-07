package canvas

import (
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

func markdownHTMLWords(source string) string {
	nodes, err := html.ParseFragment(strings.NewReader(source), &html.Node{
		Type: html.ElementNode, Data: "div", DataAtom: atom.Div,
	})
	if err != nil {
		return ""
	}
	var words strings.Builder
	boundary := false
	var visit func(*html.Node)
	visit = func(n *html.Node) {
		switch n.Type {
		case html.TextNode:
			if boundary && words.Len() != 0 {
				words.WriteByte('\n')
			}
			boundary = false
			words.WriteString(n.Data)
		case html.ElementNode:
			switch n.DataAtom {
			case atom.Script, atom.Style, atom.Template, atom.Head, atom.Title:
				return
			case atom.Br:
				if boundary && words.Len() != 0 {
					words.WriteByte('\n')
				}
				boundary = false
				words.WriteByte('\n')
				return
			}
			block := markdownHTMLBlock(n.DataAtom)
			boundary = boundary || block
			for child := n.FirstChild; child != nil; child = child.NextSibling {
				visit(child)
			}
			boundary = boundary || block
		}
	}
	for _, node := range nodes {
		visit(node)
	}
	return words.String()
}

func markdownHTMLBlock(tag atom.Atom) bool {
	switch tag {
	case atom.Address, atom.Article, atom.Aside, atom.Blockquote, atom.Dd, atom.Details, atom.Div, atom.Dl, atom.Dt,
		atom.Figcaption, atom.Figure, atom.Footer, atom.Form, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6,
		atom.Header, atom.Hr, atom.Li, atom.Main, atom.Nav, atom.Ol, atom.P, atom.Pre, atom.Section, atom.Summary,
		atom.Table, atom.Tr, atom.Ul:
		return true
	default:
		return false
	}
}
