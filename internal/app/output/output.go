package output

import (
	"io"
	"os"
	"strings"
	"sync"

	"crdx.org/oh/internal/app/graphics"
	"crdx.org/oh/internal/app/link"
	"crdx.org/oh/pkg/ui/escape"
	"crdx.org/oh/pkg/ui/overlay"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/tty"
	"crdx.org/oh/pkg/ui/width"

	"golang.org/x/term"
)

type Screen struct {
	writer io.Writer

	mutex sync.Mutex

	isMidLine        bool
	isBlankOwed      bool
	trailingNewlines int
	lastGroup        Group
	hasPrinted       bool

	isTerminal            bool
	canRepaint            bool
	marksMessages         bool
	isTextSizingSupported bool
	linkRoots             link.Roots
	status                Status
	grouping              Grouping

	columns    int
	lines      int
	column     int
	openedRows int

	isWrapping        bool
	nestedUpdates     int
	synchronisedBytes strings.Builder

	input   footer
	overlay overlay.Frame
	surface surface

	owedText              strings.Builder
	owedNewlines          int
	owedSoftBreaks        []int
	isOwedTextFromMidLine bool
	canvas                canvas
	isFrameOwed           bool

	live   liveRegion
	blocks []groupedBlock

	pictures *graphics.Cache
}

func New(writer io.Writer) *Screen {
	isTerminal := tty.Is(writer)
	self := &Screen{
		writer:        writer,
		isTerminal:    isTerminal,
		canRepaint:    isTerminal,
		marksMessages: isTerminal,
		pictures:      graphics.NewCache(),
	}

	self.measureTerminal()

	return self
}

func NewTerminalOfSize(writer io.Writer, columns int, lines int) *Screen {
	return &Screen{
		writer:        writer,
		isTerminal:    true,
		canRepaint:    true,
		marksMessages: true,
		columns:       columns,
		lines:         lines,
		pictures:      graphics.NewCache(),
	}
}

func (self *Screen) AppendOnly() *Screen {
	self.canRepaint = false
	return self
}

func (self *Screen) WithoutMessageMarks() *Screen {
	self.marksMessages = false
	return self
}

func (self *Screen) SetGrouping(grouping Grouping) bool {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	isChanged := !self.grouping.Equals(grouping)
	self.grouping = grouping
	return isChanged
}

func (self *Screen) SetTextSizingSupported(isSupported bool) {
	self.isTextSizingSupported = isSupported
}

func (self *Screen) IsTextSizingSupported() bool {
	return self.isTextSizingSupported
}

func (self *Screen) IsTerminal() bool {
	return self.isTerminal
}

func (self *Screen) GetPictureCache() *graphics.Cache {
	return self.pictures
}

func (self *Screen) GetLinkRoots() link.Roots {
	return self.linkRoots
}

func (self *Screen) LinkPathsUnder(roots link.Roots) *Screen {
	self.linkRoots = roots
	return self
}

func (self *Screen) DrawLine(text string) {
	self.drawLine(text, false, NoticeGroup)
}

func (self *Screen) DrawPanelLine(text string) {
	self.drawLine(text, false, PanelGroup)
}

func (self *Screen) DrawMarkedPanelLine(text string) {
	self.drawLine(text, true, PanelGroup)
}

func (self *Screen) RequestBlank() {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	if len(self.blocks) > 0 {
		return
	}

	self.isBlankOwed = self.hasPrinted
}

func (self *Screen) PadTop() {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	if !self.canRepaint || self.hasPrinted || len(self.blocks) > 0 {
		return
	}

	self.breakLine()
	self.requestPaint()
}

func (self *Screen) End() {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	self.seal()

	if self.isMidLine {
		self.breakLine()
		self.isMidLine = false
	}

	self.requestPaint()
}

func (self *Screen) DrawToolRow(block Block) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	self.add(block, ToolGroup)
}

func (self *Screen) drawLine(text string, isMarked bool, group Group) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	text = self.linkifyScrollback(text)
	if isMarked && self.marksMessages {
		text = escape.MessageMark + text
	}

	self.add(textBlock{text: text}, group)
}

func (self *Screen) add(block Block, group Group) {
	if len(self.blocks) > 0 {
		self.blocks = append(self.blocks, groupedBlock{Block: block, group: group})
		self.requestPaint()

		return
	}

	self.seal()
	self.makeRoomFor(group)

	if self.isMidLine {
		self.breakLine()
	}

	self.write(strings.Join(block.RenderRows(self.columns), "\n"))
	self.requestPaint()
}

func (self *Screen) measureTerminal() {
	file, ok := self.writer.(*os.File)
	if !ok {
		return
	}

	if columns, lines, err := term.GetSize(int(file.Fd())); err == nil {
		self.columns = columns
		self.lines = lines
	}
}

func (self *Screen) breakLine() {
	self.emit("\n")
}

func (self *Screen) write(text string) {
	if text == "" {
		return
	}

	self.openPendingLine()
	self.emit(text)
}

func (self *Screen) emit(text string) {
	wasMidLine := self.isMidLine
	self.hasPrinted = true
	fittedText := self.fit(text)
	self.advance(text)
	self.count(text)

	if !self.canRepaint {
		self.emitRaw(fittedText)
		return
	}

	if self.owedText.Len() == 0 {
		self.isOwedTextFromMidLine = wasMidLine
	}

	self.owedText.WriteString(fittedText)
	self.owedNewlines += strings.Count(fittedText, "\n")
}

func (self *Screen) writeRows(rows []width.ScreenRow) {
	texts := make([]string, len(rows))
	for at, row := range rows {
		texts[at] = row.Text
	}

	if strings.Join(texts, "") == "" && len(rows) <= 1 {
		return
	}

	self.openPendingLine()

	if !self.canRepaint {
		self.writeRowsAtOnce(rows, texts)
		return
	}

	for at, text := range texts {
		if at > 0 {
			self.emit("\n")
		}

		self.emit(text)

		if rows[at].HasSoftBreak {
			self.owedSoftBreaks = append(self.owedSoftBreaks, self.owedNewlines)
		}
	}
}

func (self *Screen) writeRowsAtOnce(rows []width.ScreenRow, texts []string) {
	var joinedText strings.Builder
	var fittedText strings.Builder

	for at, text := range texts {
		switch {
		case at > 0 && runsOn(rows[at-1], rows[at]):
			fittedText.WriteString(self.fitRunningOn(text))
		case at > 0:
			joinedText.WriteString("\n")
			fittedText.WriteString(self.fit("\n" + text))
		default:
			fittedText.WriteString(self.fit(text))
		}

		joinedText.WriteString(text)
	}

	self.hasPrinted = true
	self.advance(joinedText.String())
	self.count(joinedText.String())
	self.emitRaw(fittedText.String())
}

const apart = 2

func (self *Screen) makeRoomFor(next Group) {
	if !self.grouping.runsOn(self.lastGroup, next) {
		self.isBlankOwed = self.hasPrinted
	}

	self.lastGroup = next
}

func (self *Screen) openPendingLine() {
	if self.isBlankOwed {
		self.isBlankOwed = false

		for self.trailingNewlines < apart {
			self.breakLine()
		}
	}
}

func (self *Screen) advance(text string) {
	if index := strings.LastIndex(text, "\n"); index >= 0 {
		self.isMidLine = false
		text = text[index+1:]
	}

	if text != "" {
		self.isMidLine = true
	}
}

func (self *Screen) count(styledText string) {
	text := style.Strip(styledText)
	trailingNewlines := len(text) - len(strings.TrimRight(text, "\n"))

	if trailingNewlines == len(text) {
		self.trailingNewlines += trailingNewlines
		return
	}

	self.trailingNewlines = trailingNewlines
}

func (self *Screen) linkifyScrollback(text string) string {
	if !self.isTerminal || self.linkRoots.IsEmpty() {
		return text
	}

	return link.Render(text, self.linkRoots.WithoutScratch())
}

func (self *Screen) emitRaw(text string) {
	if self.nestedUpdates > 0 {
		self.synchronisedBytes.WriteString(text)
		return
	}

	self.writeRaw(text)
}

func (self *Screen) writeRaw(text string) {
	_, _ = io.WriteString(self.writer, text+self.pictures.Observe(text))
}
