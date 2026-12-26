package html2md

import (
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"crdx.org/oh/internal/textwriter"
)

func Convert(root *html.Node) string {
	var output textwriter.Writer
	for child := root.FirstChild; child != nil; child = child.NextSibling {
		renderMarkdownNode(&output, child, false)
	}
	return strings.TrimSpace(output.String())
}

func renderMarkdownNode(output *textwriter.Writer, node *html.Node, isInline bool) {
	if node.Type == html.TextNode {
		output.WriteText(node.Data)
		return
	}
	if node.Type != html.ElementNode && node.Type != html.DocumentNode {
		return
	}

	switch node.Data {
	case "h1", "h2", "h3", "h4", "h5", "h6":
		level := int(node.Data[1] - '0')
		output.WriteNewlines(2)
		output.WriteRaw(strings.Repeat("#", level) + " ")
		renderMarkdownChildren(output, node, true)
		output.WriteNewlines(2)
	case "p":
		if !isInline {
			output.WriteNewlines(2)
		}
		renderMarkdownChildren(output, node, true)
		if !isInline {
			output.WriteNewlines(2)
		}
	case "div", "section", "article", "header", "footer", "main", "figure", "figcaption", "details", "summary":
		if !isInline {
			output.WriteNewlines(1)
		}
		renderMarkdownChildren(output, node, isInline)
		if !isInline {
			output.WriteNewlines(1)
		}
	case "br":
		output.WriteNewlines(1)
	case "hr":
		output.WriteNewlines(2)
		output.WriteRaw("---")
		output.WriteNewlines(2)
	case "strong", "b":
		output.WriteRaw("**")
		renderMarkdownChildren(output, node, true)
		output.WriteRaw("**")
	case "em", "i":
		output.WriteRaw("*")
		renderMarkdownChildren(output, node, true)
		output.WriteRaw("*")
	case "code":
		output.WriteRaw("`")
		renderMarkdownChildren(output, node, true)
		output.WriteRaw("`")
	case "pre":
		output.WriteNewlines(2)
		output.WriteRaw("```\n" + strings.TrimSpace(collectText(node)) + "\n```")
		output.WriteNewlines(2)
	case "a":
		renderLink(output, node)
	case "img":
		renderImage(output, node)
	case "blockquote":
		renderBlockquote(output, node)
	case "ul":
		renderList(output, node, false, 0)
	case "ol":
		renderList(output, node, true, 0)
	case "li":
		renderMarkdownChildren(output, node, true)
	default:
		renderMarkdownChildren(output, node, isInline)
	}
}

func renderMarkdownChildren(output *textwriter.Writer, parent *html.Node, isInline bool) {
	for child := parent.FirstChild; child != nil; child = child.NextSibling {
		renderMarkdownNode(output, child, isInline)
	}
}

func renderLink(output *textwriter.Writer, node *html.Node) {
	href := findAttribute(node, "href")
	if href == "" {
		renderMarkdownChildren(output, node, true)
		return
	}
	output.WriteRaw("[")
	renderMarkdownChildren(output, node, true)
	output.WriteRaw("](" + href + ")")
}

func renderImage(output *textwriter.Writer, node *html.Node) {
	source := findAttribute(node, "src")
	if source == "" {
		return
	}
	output.WriteRaw("![" + findAttribute(node, "alt") + "](" + source + ")")
}

func renderBlockquote(output *textwriter.Writer, node *html.Node) {
	var quotedText textwriter.Writer
	renderMarkdownChildren(&quotedText, node, false)
	text := strings.TrimSpace(quotedText.String())
	if text == "" {
		return
	}

	output.WriteNewlines(2)
	for line := range strings.SplitSeq(text, "\n") {
		output.WriteRaw("> " + line)
		output.WriteNewlines(1)
	}
	output.WriteNewlines(1)
}

func renderList(output *textwriter.Writer, node *html.Node, isOrdered bool, depth int) {
	output.WriteNewlines(1)
	index := 1
	if start, err := strconv.Atoi(strings.TrimSpace(findAttribute(node, "start"))); err == nil {
		index = start
	}
	for item := node.FirstChild; item != nil; item = item.NextSibling {
		if item.Type != html.ElementNode || item.Data != "li" {
			continue
		}

		output.WriteRaw(strings.Repeat("    ", depth))
		if isOrdered {
			output.WriteRaw(fmt.Sprintf("%d. ", index))
			index++
		} else {
			output.WriteRaw("- ")
		}

		for child := item.FirstChild; child != nil; child = child.NextSibling {
			if child.Type == html.ElementNode && (child.Data == "ul" || child.Data == "ol") {
				renderList(output, child, child.Data == "ol", depth+1)
				continue
			}
			renderMarkdownNode(output, child, true)
		}
		output.WriteNewlines(1)
	}
	output.WriteNewlines(1)
}

func collectText(node *html.Node) string {
	var output strings.Builder
	var walk func(*html.Node)
	walk = func(current *html.Node) {
		if current.Type == html.TextNode {
			output.WriteString(current.Data)
		}
		if current.Type == html.ElementNode && current.Data == "br" {
			output.WriteByte('\n')
		}
		for child := current.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(node)
	return output.String()
}

func findAttribute(node *html.Node, name string) string {
	for _, attribute := range node.Attr {
		if attribute.Key == name {
			return attribute.Val
		}
	}
	return ""
}
