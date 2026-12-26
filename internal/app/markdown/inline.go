package markdown

import (
	"strings"

	"crdx.org/col"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/util"

	"crdx.org/oh/internal/app/link"
	"crdx.org/oh/pkg/ui/style"
)

const reset = "\x1b[0m"

func (self *renderer) renderInline(parent ast.Node) string {
	var out strings.Builder

	for node := parent.FirstChild(); node != nil; node = node.NextSibling() {
		out.WriteString(self.renderInlineNode(node))
	}

	return out.String()
}

func (self *renderer) renderInlineNode(node ast.Node) string {
	switch node := node.(type) {
	case *ast.Text:
		return style.Answer(self.resolveText(node)) + renderLineBreak(node)

	case *ast.String:
		return style.Answer(string(node.Value))

	case *ast.CodeSpan:
		return style.Code(self.collectWords(node))

	case *ast.Emphasis:
		if node.Level >= 2 {
			return over(col.Bold, self.renderInline(node))
		}

		return over(col.Italic, self.renderInline(node))

	case *ast.Link:
		address := string(node.Destination)
		label := self.renderHyperlink(style.Link(self.renderInline(node)), address)
		return label + style.Address(" ("+address+")")

	case *ast.Image:
		address := style.Address("(" + string(node.Destination) + ")")

		words := self.renderInline(node)
		if style.Strip(words) == "" {
			return address
		}

		return style.Link(words) + " " + address

	case *ast.AutoLink:
		address := string(node.URL(self.source))
		if node.AutoLinkType == ast.AutoLinkEmail {
			address = "mailto:" + address
		}
		return self.renderHyperlink(style.Link(string(node.URL(self.source))), address)

	case *ast.RawHTML:
		return style.Subtle(self.collectRaw(node))
	}

	if styledText, isExtension := self.renderExtensionInline(node); isExtension {
		return styledText
	}

	return self.renderInline(node)
}

func (self *renderer) cellsOf(row ast.Node) []string {
	var cells []string

	for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
		cells = append(cells, self.linkPaths(self.renderInline(cell)))
	}

	return cells
}

func (self *renderer) renderHyperlink(text string, address string) string {
	if !self.shouldRenderHyperlinks {
		return text
	}

	return link.RenderWebURL(text, address)
}

func (self *renderer) resolveText(node *ast.Text) string {
	value := node.Segment.Value(self.source)

	if node.IsRaw() {
		return string(value)
	}

	return string(util.ResolveEntityNames(util.ResolveNumericReferences(
		util.UnescapePunctuations(value),
	)))
}

func renderLineBreak(node *ast.Text) string {
	if node.SoftLineBreak() || node.HardLineBreak() {
		return "\n"
	}

	return ""
}

func (self *renderer) collectWords(parent ast.Node) string {
	var out strings.Builder

	for node := parent.FirstChild(); node != nil; node = node.NextSibling() {
		if textNode, is := node.(*ast.Text); is {
			out.Write(textNode.Segment.Value(self.source))
		}
	}

	return out.String()
}

func (self *renderer) collectRaw(node *ast.RawHTML) string {
	var out strings.Builder

	for i := range node.Segments.Len() {
		segment := node.Segments.At(i)
		out.Write(segment.Value(self.source))
	}

	return out.String()
}

func over(paint style.Style, text string) string {
	stylePrefix := strings.TrimSuffix(paint(""), reset)
	if stylePrefix == "" {
		return text
	}

	return paint(strings.TrimSuffix(strings.ReplaceAll(text, reset, reset+stylePrefix), stylePrefix))
}
