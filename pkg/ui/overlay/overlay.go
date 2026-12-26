package overlay

import (
	"slices"
	"strings"
	"time"

	"crdx.org/oh/pkg/ui/ansi"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

const (
	marginDivisor = 10
	frameColumns  = 4
	frameLines    = 2
	ruleEdge      = 2
	labelPadding  = ruleEdge + 2
	closeKey      = 'q'
	refresh       = time.Second
)

type Content interface {
	GetTitle() string
	GetStatus() string
	Draw(columns int, lines int) []string
	Apply(keypress key.Key) bool
	Refresh(now time.Time)
	IsLive() bool
}

type Rule struct {
	Row   int
	Start int
	End   int
}

type Joints struct {
	Columns []int
	Rules   []Rule
}

type JointReporter interface {
	GetJoints() Joints
}

type ProgressReporter interface {
	GetProgress() string
}

func ProgressOf(content Content) string {
	if reporter, isReporter := content.(ProgressReporter); isReporter {
		return reporter.GetProgress()
	}
	return ""
}

func JointsOf(content Content) Joints {
	if reporter, isReporter := content.(JointReporter); isReporter {
		return reporter.GetJoints()
	}
	return Joints{}
}

type Frame struct {
	Text        string
	Margin      int
	Lines       int
	KeepsCursor bool
}

type Dialog struct {
	content   Content
	refreshAt time.Time
}

func New(content Content) *Dialog {
	return &Dialog{content: content}
}

func (self *Dialog) Apply(keypress key.Key) bool {
	if self.content.Apply(keypress) {
		return false
	}
	return keypress.IsCancel() || keypress.Code == key.Rune && keypress.Value == closeKey && keypress.Mod == 0
}

func (self *Dialog) Refresh(now time.Time) {
	if !self.content.IsLive() || now.Before(self.refreshAt) {
		return
	}
	isFirstFrame := self.refreshAt.IsZero()
	self.refreshAt = now.Add(refresh)
	if !isFirstFrame {
		self.content.Refresh(now)
	}
}

func (self *Dialog) RefreshNow(now time.Time) {
	if !self.content.IsLive() {
		return
	}
	self.refreshAt = now.Add(refresh)
	self.content.Refresh(now)
}

func (self *Dialog) GetNextRefresh() time.Time {
	if !self.content.IsLive() {
		return time.Time{}
	}
	return self.refreshAt
}

func MeasureInterior(boxColumns int, boxLines int) (int, int) {
	if boxColumns <= frameColumns || boxLines <= frameLines {
		return max(1, boxColumns), max(1, boxLines)
	}
	return boxColumns - 3, boxLines - frameLines
}

func Around(columns int, lines int) (int, int) {
	return columns + 3, lines + frameLines
}

func (self *Dialog) BuildOverlay(columns int, lines int) Frame {
	return Frame{Text: self.renderFrame(columns, lines, ansi.NextRow), Margin: lines / marginDivisor, Lines: lines}
}

func (self *Dialog) RenderFrame(columns int, lines int) string {
	return ansi.Home + self.renderFrame(columns, lines, "\r\n")
}

func (self *Dialog) RenderBox(boxColumns int, boxLines int) []string {
	interior, bodyLines := MeasureInterior(boxColumns, boxLines)
	if boxColumns <= frameColumns || boxLines <= frameLines {
		content := self.content.Draw(interior, bodyLines)
		rows := make([]string, bodyLines)
		for index := range rows {
			rows[index] = fit(getRow(content, index), boxColumns)
		}
		return rows
	}

	borderWidth := boxColumns - 2
	status := self.content.GetStatus()
	var footer []string
	hasRule := false
	if status != "" && width.Of(status) > borderWidth-labelPadding-ruleEdge {
		footer = width.Wrap(status, interior-1)
		footer = footer[:min(len(footer), bodyLines)]
		status = ""
		bodyLines -= len(footer)
		hasRule = bodyLines > 1
		if hasRule {
			bodyLines--
		}
	}
	content := self.content.Draw(interior, max(1, bodyLines))
	joints := JointsOf(self.content)
	lineJoints := make([]int, 0, len(joints.Columns))
	for _, column := range joints.Columns {
		lineJoints = append(lineJoints, column+1)
	}
	bottomJoints := lineJoints
	if hasRule {
		bottomJoints = nil
	}
	header, bottom := renderBorders(self.content.GetTitle(), ProgressOf(self.content), status, borderWidth, lineJoints, bottomJoints)
	rows := make([]string, 0, boxLines)
	rows = append(rows, header)
	side := style.Border("│")
	for index := range bodyLines {
		left, padding, right := side, " ", side
		for _, rule := range joints.Rules {
			if rule.Row != index {
				continue
			}
			if rule.Start == 0 {
				left, padding = style.Border("├"), style.Border("─")
			}
			if rule.End >= interior {
				right = style.Border("┤")
			}
		}
		rows = append(rows, left+padding+fit(getRow(content, index), interior)+right)
	}
	if hasRule {
		rows = append(rows, style.Border("├"+renderRule(borderWidth, 0, lineJoints, "┴")+"┤"))
	}
	for _, row := range footer {
		rows = append(rows, side+" "+fit(row, interior)+side)
	}
	return append(rows, bottom)
}

func (self *Dialog) renderFrame(columns int, lines int, nextRow string) string {
	left, top := columns/marginDivisor, lines/marginDivisor
	var frame strings.Builder
	if top > 0 {
		frame.WriteString(ansi.MoveDown(top))
	}
	inset := ""
	if left > 0 {
		inset = ansi.MoveRight(left)
	}
	frame.WriteString(inset)
	frame.WriteString(strings.Join(self.RenderBox(columns-2*left, lines-2*top), nextRow+inset))
	return frame.String()
}

func getRow(rows []string, index int) string {
	if index < len(rows) {
		return rows[index]
	}
	return ""
}

func fit(row string, columns int) string {
	row = width.Elide(row, columns)
	return row + strings.Repeat(" ", max(0, columns-width.Of(row)))
}

func renderBorders(title string, progress string, status string, columns int, topJoints []int, bottomJoints []int) (string, string) {
	room := columns - labelPadding - ruleEdge
	bottom := style.Border("╰" + renderRule(columns, 0, bottomJoints, "┴") + "╯")
	if room < 1 {
		return style.Border("╭" + renderRule(columns, 0, topJoints, "┬") + "╮"), bottom
	}
	edge := strings.Repeat("─", ruleEdge)
	progressColumns := width.Of(progress) + labelPadding
	if progress == "" || progressColumns >= room {
		progress, progressColumns = "", 0
	}
	title = width.Elide(style.Accent(title), room-progressColumns)
	left := style.Border("╭"+edge) + " " + title + " "
	start := labelPadding + width.Of(title)
	tail := columns - start - progressColumns
	top := left + style.Border(renderRule(tail, start, topJoints, "┬")+"╮")
	if progress != "" {
		top = left + style.Border(renderRule(tail, start, topJoints, "┬")) + " " + progress + " " + style.Border(edge+"╮")
	}
	if status != "" {
		status = width.Elide(status, room)
		lead := columns - labelPadding - width.Of(status)
		bottom = style.Border("╰"+renderRule(lead, 0, bottomJoints, "┴")) + " " + status + " " + style.Border(edge+"╯")
	}
	return top, bottom
}

func renderRule(count int, start int, joints []int, joint string) string {
	var line strings.Builder
	for index := range count {
		if slices.Contains(joints, start+index) {
			line.WriteString(joint)
		} else {
			line.WriteString("─")
		}
	}
	return line.String()
}
