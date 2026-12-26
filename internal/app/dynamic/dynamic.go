package dynamic

import (
	"strings"
	"sync"
	"time"

	"crdx.org/oh/internal/app/spinner"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

const (
	reveal   = time.Second
	patience = 5 * time.Second

	narrowestFullRow = 60
)

type Label interface {
	Elide(room int) Label
	Render() string
	MeasureWidth() int
}

type LeadingLabel interface {
	Label

	MeasureLeadWidth() int
}

type LeanLabel interface {
	Label

	MakeLean() Label
}

func makeLabelLean(label Label) (Label, bool) {
	fullLabel, isLean := label.(LeanLabel)
	if !isLean {
		return label, false
	}

	return fullLabel.MakeLean(), true
}

func measureLeadWidth(label Label) int {
	leadingLabel, isLeading := label.(LeadingLabel)
	if !isLeading {
		return 0
	}

	return leadingLabel.MeasureLeadWidth()
}

type RowState int

const (
	Running RowState = iota
	Done
	Succeeded
	Failed
	Cancelled
)

type row struct {
	label     Label
	state     RowState
	startedAt time.Time
	timeLimit time.Duration

	timeTaken time.Duration
	summary   string
	metrics   string
}

type Block struct {
	refresh      func()
	mutex        sync.Mutex
	rows         []row
	spinnerFrame int
	isSlow       bool
	heldAt       time.Time
	stop         chan struct{}
	stopWait     sync.WaitGroup
}

func NewBlock(refresh func()) *Block {
	self := &Block{
		refresh: refresh,
		stop:    make(chan struct{}),
	}

	self.stopWait.Add(1)

	go self.run()

	return self
}

func (self *Block) Add(label Label, timeLimit time.Duration) int {
	index := 0

	self.change(func() {
		self.rows = append(self.rows, row{label: label, startedAt: self.getStartTime(), timeLimit: timeLimit})
		index = len(self.rows) - 1
	})

	return index
}

func RenderRunningLine(label Label, elapsedTime time.Duration, timeLimit time.Duration, columns int) string {
	startedAt := time.Unix(0, 0)
	block := Block{
		isSlow:       elapsedTime >= reveal,
		spinnerFrame: int(elapsedTime / spinner.Activity.RefreshInterval()),
		heldAt:       startedAt.Add(elapsedTime),
	}

	return block.renderLine(row{label: label, startedAt: startedAt, timeLimit: timeLimit}, columns)
}

type FinishedRow struct {
	Label     Label
	State     RowState
	TimeTaken time.Duration
	Summary   string
}

func (self FinishedRow) RenderRows(columns int) []string {
	finishedRow := row{label: self.Label, state: self.State, timeTaken: self.TimeTaken, summary: summarise(self.Summary)}

	return []string{(&Block{}).renderLine(finishedRow, columns)}
}

func (self *Block) HoldTiming() {
	self.change(func() {
		if self.heldAt.IsZero() {
			self.heldAt = time.Now()
		}
	})
}

func (self *Block) ResumeTiming() {
	self.change(func() {
		if self.heldAt.IsZero() {
			return
		}

		waitedTime := time.Since(self.heldAt)
		self.heldAt = time.Time{}

		for i := range self.rows {
			if self.rows[i].state == Running {
				self.rows[i].startedAt = self.rows[i].startedAt.Add(waitedTime)
			}
		}
	})
}

func (self *Block) RenderRows(columns int) []string {
	rows, _ := self.RenderRowsWithPriority(columns)

	return rows
}

func (self *Block) RenderRowsWithPriority(columns int) ([]string, []int) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	rows := make([]string, 0, len(self.rows))
	priority := make([]int, 0, len(self.rows))

	for _, item := range self.rows {
		priority = append(priority, len(rows))
		rows = append(rows, self.renderLine(item, columns))
	}

	return rows, priority
}

func (self *Block) FinaliseRowWithLabel(
	rowIndex int,
	label Label,
	state RowState,
	timeTaken time.Duration,
	summary string,
	metrics string,
) {
	self.finaliseRow(rowIndex, label, state, timeTaken, summary, metrics)
}

const widestSummaryRead = 1024

func summarise(text string) string {
	if len(text) > widestSummaryRead {
		text = strings.ToValidUTF8(text[:widestSummaryRead], "")
	}

	return strutil.Flatten(text)
}

func (self *Block) Stop() {
	close(self.stop)
	self.stopWait.Wait()
}

func (self *Block) Close(state RowState) {
	self.Stop()

	self.change(func() {
		for i := range self.rows {
			if self.rows[i].state == Running {
				self.rows[i].state = state
				self.rows[i].timeTaken = self.measureElapsedTime(self.rows[i])
			}
		}

		self.isSlow = false
	})
}

func (self *Block) Relabel(rowIndex int, label Label) {
	self.change(func() {
		if rowIndex >= 0 && rowIndex < len(self.rows) {
			self.rows[rowIndex].label = label
		}
	})
}

func (self *Block) finaliseRow(
	rowIndex int,
	label Label,
	state RowState,
	timeTaken time.Duration,
	summary string,
	metrics string,
) {
	self.change(func() {
		if rowIndex < 0 || rowIndex >= len(self.rows) || self.rows[rowIndex].state != Running {
			return
		}

		if label != nil {
			self.rows[rowIndex].label = label
		}
		self.rows[rowIndex].state = state
		self.rows[rowIndex].timeTaken = timeTaken
		self.rows[rowIndex].metrics = metrics
		self.rows[rowIndex].summary = summarise(summary)
	})
}

func (self *Block) change(mutate func()) {
	self.mutex.Lock()
	mutate()
	self.mutex.Unlock()

	self.refresh()
}

func (self *Block) run() {
	defer self.stopWait.Done()

	select {
	case <-self.stop:
		return
	case <-time.After(reveal):
	}

	self.change(func() { self.isSlow = true })

	ticker := time.NewTicker(spinner.Activity.RefreshInterval())
	defer ticker.Stop()

	for {
		select {
		case <-self.stop:
			return
		case <-ticker.C:
			if self.isHeld() {
				continue
			}

			self.change(func() { self.spinnerFrame++ })
		}
	}
}

func (self *Block) isHeld() bool {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	return !self.heldAt.IsZero()
}

const failureShare = 2

func (self *Block) renderLine(row row, columns int) string {
	label := row.label
	if lean, isLean := makeLabelLean(label); isLean && columns > 0 && columns < narrowestFullRow {
		label = lean
	}
	summary := row.summary
	markRoom := 0
	if mark := self.getProgressIndicator(row); mark != "" {
		markRoom = style.MeasureWidth(mark) + 1
	}
	lead := min(measureLeadWidth(label), max(columns-markRoom, 0))

	result := ""
	if columns <= 0 || columns > lead {
		result = self.fitResult(row, columns-lead, label.MeasureWidth()-lead)
	}

	if columns > 0 {
		room := columns - style.MeasureWidth(result) - measureResultSpacing(result)

		summary = width.Elide(summary, measureSummaryRoom(row.state, room-lead, label.MeasureWidth()-lead))

		if summary != "" {
			room -= width.Of(summary) + 1
		}

		label = label.Elide(room)
	}

	return strutil.JoinNonEmpty(label.Render(), result, formatSummary(row.state, summary))
}

func measureSummaryRoom(state RowState, room int, labelWidth int) int {
	spare := room - labelWidth - 1

	if state == Failed || state == Cancelled {
		return max(spare, room/failureShare)
	}

	return spare
}

func formatSummary(state RowState, summary string) string {
	if summary == "" {
		return ""
	}

	if state == Failed {
		return style.Failure(summary)
	}

	return style.Subtle(summary)
}

func measureResultSpacing(result string) int {
	if result == "" {
		return 0
	}

	return 1
}

func (self *Block) fitResult(row row, columns int, labelWidth int) string {
	result := self.getResult(row)

	if columns <= 0 || style.MeasureWidth(result)+measureLabelGuard(result, labelWidth) <= columns {
		return result
	}

	if mark := self.getProgressIndicator(row); style.MeasureWidth(mark) <= columns {
		return mark
	}

	return ""
}

func measureLabelGuard(result string, labelWidth int) int {
	if labelWidth == 0 {
		return 0
	}

	return measureResultSpacing(result) + 1
}

func (self *Block) getStartTime() time.Time {
	if self.heldAt.IsZero() {
		return time.Now()
	}

	return self.heldAt
}

func (self *Block) measureElapsedTime(item row) time.Duration {
	if self.heldAt.IsZero() {
		return time.Since(item.startedAt)
	}

	return self.heldAt.Sub(item.startedAt)
}

func (self *Block) getResult(row row) string {
	if row.state == Running {
		return getResultText(
			self.getProgressIndicator(row),
			self.measureElapsedTime(row).Truncate(time.Second),
			row.timeLimit,
			"",
		)
	}

	return getResultText(self.getProgressIndicator(row), row.timeTaken, 0, row.metrics)
}

func (self *Block) getProgressIndicator(row row) string {
	if row.state != Running {
		return GetGlyph(row.state)
	}

	if !self.isSlow {
		return ""
	}

	return style.Spinner(spinner.Activity.GetFrame(self.spinnerFrame))
}

func getResultText(mark string, took time.Duration, timeLimit time.Duration, measuredText string) string {
	waitedText := ""
	if took >= patience {
		waitedText = style.Spinner(util.FormatCompactDuration(took))
		if timeLimit > 0 {
			waitedText += style.Subtle("/" + util.FormatCompactDuration(timeLimit))
		}
	}

	return strutil.JoinNonEmpty(mark, waitedText, measuredText)
}

func GetGlyph(state RowState) string {
	switch state {
	case Failed:
		return style.Failure("✗")
	case Cancelled:
		return style.CancelledCall("–")
	case Succeeded:
		return style.Success("✓")
	case Running, Done:
		return ""
	}

	return ""
}
