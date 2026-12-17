package markdown

import (
	"strconv"
	"strings"

	"crdx.org/col"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"

	"crdx.org/oh/internal/app/link"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

const tab = "    "

var markdownParser = goldmark.New(goldmark.WithExtensions(extension.GFM)).Parser()

type PictureDrawer interface {
	DrawPicture(path string, columns int) ([]string, bool)
}

type Options struct {
	Columns                int
	ShouldRenderHyperlinks bool
	LinkRoot               link.Roots
	Pictures               PictureDrawer
	ShouldSoftWrapCode     bool
}

func Render(markdown string, columns int) []string {
	return width.Texts(render(markdown, Options{Columns: columns}, nil))
}

func RenderWithHyperlinksUnder(markdown string, columns int, linkRoot link.Roots) []string {
	return width.Texts(render(markdown, Options{
		Columns:                columns,
		ShouldRenderHyperlinks: true,
		LinkRoot:               linkRoot,
	}, nil))
}

func RenderWith(markdown string, options Options) []width.ScreenRow {
	return render(markdown, options, nil)
}

func EndsWithTable(markdown string) bool {
	source := []byte(strings.ReplaceAll(markdown, "\t", tab))
	document := markdownParser.Parse(text.NewReader(source))

	return isTable(document.LastChild())
}

type StreamRenderer struct {
	highlightedRows         map[highlightedCode][]string
	earlierHighlightedRows  map[highlightedCode][]string
	hasLinkReference        bool
	stableCandidateStart    int
	hasStableCandidateStart bool
	settledRows             int
}

func (self *StreamRenderer) Render(markdown string, columns int) []string {
	return width.Texts(self.render(markdown, Options{Columns: columns}))
}

func (self *StreamRenderer) Reset() {
	self.highlightedRows = nil
	self.earlierHighlightedRows = nil
	self.hasLinkReference = false
	self.stableCandidateStart = 0
	self.hasStableCandidateStart = false
	self.settledRows = 0
}

func (self *StreamRenderer) render(markdown string, options Options) []width.ScreenRow {
	self.earlierHighlightedRows = self.highlightedRows
	self.highlightedRows = nil
	self.hasLinkReference = false
	self.stableCandidateStart = 0
	self.hasStableCandidateStart = false
	self.settledRows = 0

	return render(markdown, options, self)
}

func render(markdown string, options Options, stream *StreamRenderer) []width.ScreenRow {
	source := []byte(strings.ReplaceAll(markdown, "\t", tab))
	parserContext := parser.NewContext()
	document := markdownParser.Parse(text.NewReader(source), parser.WithContext(parserContext))
	var settledBefore ast.Node
	if stream != nil {
		stream.hasLinkReference = len(parserContext.References()) > 0
		if lastBlock := document.LastChild(); lastBlock != nil {
			settledBefore = lastBlock.PreviousSibling()
			if candidate := settledBefore; candidate != nil && candidate.Pos() >= 0 {
				contentStart := originalOffset(markdown, candidate.Pos())
				stream.stableCandidateStart = strings.LastIndexByte(markdown[:contentStart], '\n') + 1
				stream.hasStableCandidateStart = true
			}
		}
	}

	renderer := &renderer{
		source:                 source,
		columns:                options.Columns,
		stream:                 stream,
		document:               document,
		settledBefore:          settledBefore,
		shouldRenderHyperlinks: options.ShouldRenderHyperlinks,
		linkRoot:               options.LinkRoot,
		pictures:               options.Pictures,
		shouldSoftWrapCode:     options.ShouldSoftWrapCode,
	}
	renderer.blocks(document)

	return renderer.rows
}

func originalOffset(markdown string, expandedOffset int) int {
	expandedAt := 0
	for originalAt := range len(markdown) {
		if expandedAt >= expandedOffset {
			return originalAt
		}
		if markdown[originalAt] == '\t' {
			expandedAt += len(tab)
		} else {
			expandedAt++
		}
	}
	return len(markdown)
}

type renderer struct {
	source                 []byte
	columns                int
	isTight                bool
	rows                   []width.ScreenRow
	stream                 *StreamRenderer
	document               ast.Node
	settledBefore          ast.Node
	shouldRenderHyperlinks bool
	linkRoot               link.Roots
	pictures               PictureDrawer
	shouldSoftWrapCode     bool
}

func (self *renderer) blocks(parent ast.Node) {
	for node := parent.FirstChild(); node != nil; node = node.NextSibling() {
		unseparatedRowCount := len(self.rows)
		if parent == self.document && node == self.settledBefore {
			self.stream.settledRows = unseparatedRowCount
		}
		if len(self.rows) > 0 && !self.isTight {
			self.add("")
		}

		separatedRowCount := len(self.rows)
		self.block(node)
		if len(self.rows) == separatedRowCount {
			self.rows = self.rows[:unseparatedRowCount]
		}
	}

	for len(self.rows) > 0 && self.rows[len(self.rows)-1] == (width.ScreenRow{}) {
		self.rows = self.rows[:len(self.rows)-1]
	}
}

func (self *renderer) block(node ast.Node) {
	switch node := node.(type) {
	case *ast.Heading:
		heading := self.inline(node)
		if strings.TrimSpace(style.Plain(heading)) == "" {
			return
		}

		self.appendWrapped(over(col.Bold, style.Heading.Over(heading)))

	case *ast.FencedCodeBlock:
		language := string(node.Language(self.source))
		lines := self.lines(node)
		self.code(self.emphasise(lines, language))

	case *ast.CodeBlock:
		self.code(emphasise(self.lines(node), ""))

	case *ast.HTMLBlock:
		self.code(emphasise(self.lines(node), ""))

	case *ast.ThematicBreak:
		self.add(style.Border(strings.Repeat("─", max(self.columns, 0))))

	case *ast.Blockquote:
		self.quote(node)

	case *ast.List:
		self.list(node)

	case *ast.LinkReferenceDefinition:

	case *ast.Paragraph, *ast.TextBlock:
		if self.picture(node) {
			return
		}

		self.appendWrapped(self.inline(node))

	default:
		if self.extensionBlock(node) {
			return
		}

		self.appendWrapped(self.inline(node))
	}
}

func (self *renderer) appendWrapped(styledText string) {
	self.add(width.Wrap(self.linkPaths(styledText), self.columns)...)
}

func (self *renderer) add(texts ...string) {
	self.rows = append(self.rows, width.HardRows(texts)...)
}

func (self *renderer) linkPaths(text string) string {
	if !self.shouldRenderHyperlinks || self.linkRoot.IsEmpty() {
		return text
	}

	return link.Render(text, self.linkRoot)
}

type highlightedCode struct {
	language string
	source   string
}

func (self *renderer) emphasise(lines []string, language string) []string {
	if self.stream == nil {
		return emphasise(lines, language)
	}

	code := highlightedCode{language: language, source: strings.Join(lines, "\n")}
	rows, isRemembered := self.stream.highlightedRows[code]
	if !isRemembered {
		rows, isRemembered = self.stream.earlierHighlightedRows[code]
	}
	if !isRemembered {
		rows = emphasise(lines, language)
	}

	if self.stream.highlightedRows == nil {
		self.stream.highlightedRows = map[highlightedCode][]string{}
	}
	self.stream.highlightedRows[code] = rows

	return rows
}

func (self *renderer) code(lines []string) {
	for _, line := range lines {
		if strings.TrimSpace(style.Plain(line)) == "" {
			self.add("")
			continue
		}

		if self.shouldSoftWrapCode {
			self.rows = append(self.rows, width.Fold(self.linkPaths(line), self.columns)...)
			continue
		}

		self.add(width.Wrap(self.linkPaths(line), self.columns)...)
	}
}

func (self *renderer) quote(node ast.Node) {
	lead, room := margin(self.columns, "│ ")

	inner := &renderer{
		source:                 self.source,
		columns:                room,
		stream:                 self.stream,
		shouldRenderHyperlinks: self.shouldRenderHyperlinks,
		linkRoot:               self.linkRoot,
		pictures:               self.pictures,
	}
	inner.blocks(node)

	for _, row := range inner.rows {
		self.add(style.Border(lead) + over(style.Quote, row.Text))
	}
}

func (self *renderer) list(node *ast.List) {
	number := node.Start
	firstRowCount := len(self.rows)

	for item := node.FirstChild(); item != nil; item = item.NextSibling() {
		marker := "• "

		if node.IsOrdered() {
			marker = strconv.Itoa(number) + ". "
			number++
		}

		unseparatedRowCount := len(self.rows)
		if item.HasBlankPreviousLines() && len(self.rows) > firstRowCount {
			self.add("")
		}

		separatedRowCount := len(self.rows)
		self.item(marker, item)
		if len(self.rows) == separatedRowCount {
			self.rows = self.rows[:unseparatedRowCount]
		}
	}
}

func (self *renderer) item(marker string, node ast.Node) {
	room := self.columns - width.Of(marker)
	if room < 1 {
		if self.drawsNothing(node) {
			return
		}

		self.appendWrapped(style.Bullet(marker) + self.inline(node))
		return
	}

	inner := &renderer{
		source:                 self.source,
		columns:                room,
		isTight:                true,
		stream:                 self.stream,
		shouldRenderHyperlinks: self.shouldRenderHyperlinks,
		linkRoot:               self.linkRoot,
		pictures:               self.pictures,
	}
	inner.blocks(node)

	hangingIndent := strings.Repeat(" ", width.Of(marker))

	for i, row := range inner.rows {
		if i == 0 {
			self.add(style.Bullet(marker) + row.Text)
			continue
		}

		if row.Text == "" {
			self.add("")
			continue
		}

		self.add(hangingIndent + row.Text)
	}
}

func (self *renderer) drawsNothing(node ast.Node) bool {
	contents := &renderer{
		source:                 self.source,
		columns:                max(self.columns, 1),
		isTight:                true,
		shouldRenderHyperlinks: self.shouldRenderHyperlinks,
		linkRoot:               self.linkRoot,
		shouldSoftWrapCode:     self.shouldSoftWrapCode,
	}
	contents.blocks(node)

	return len(contents.rows) == 0
}

func (self *renderer) lines(node ast.Node) []string {
	segments := node.Lines()
	lines := make([]string, 0, segments.Len())

	for i := range segments.Len() {
		segment := segments.At(i)
		lines = append(lines, strings.TrimRight(string(segment.Value(self.source)), "\n"))
	}

	return lines
}

func margin(cells int, prefix string) (string, int) {
	if prefixWidth := width.Of(prefix); cells > prefixWidth {
		return prefix, cells - prefixWidth
	}

	return "", cells
}
