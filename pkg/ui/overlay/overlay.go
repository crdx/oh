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
	Title() string
	Status() string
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
	Joints() Joints
}

func JointsOf(content Content) Joints {
	if reporter, isReporter := content.(JointReporter); isReporter {
		return reporter.Joints()
	}
	return Joints{}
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

func (self *Dialog) NextRefresh() time.Time {
	if !self.content.IsLive() {
		return time.Time{}
	}
	return self.refreshAt
}

func (self *Dialog) Overlay(columns int, lines int) (string, int) {
	return self.frame(columns, lines, ansi.NextRow), lines / marginDivisor
}

func (self *Dialog) Frame(columns int, lines int) string {
	return ansi.Home + self.frame(columns, lines, "\r\n")
}

func (self *Dialog) frame(columns int, lines int, nextRow string) string {
	left, top := columns/marginDivisor, lines/marginDivisor
	boxColumns, boxLines := columns-2*left, lines-2*top
	var frame strings.Builder
	if top > 0 {
		frame.WriteString(ansi.Down(top))
	}
	inset := ""
	if left > 0 {
		inset = ansi.Right(left)
	}
	if boxColumns <= frameColumns || boxLines <= frameLines {
		rows := self.content.Draw(max(1, boxColumns), max(1, boxLines))
		for index := range max(1, boxLines) {
			if index > 0 {
				frame.WriteString(nextRow)
			}
			frame.WriteString(inset)
			frame.WriteString(fit(rowAt(rows, index), boxColumns))
		}
		return frame.String()
	}

	borderWidth := boxColumns - 2
	interior := borderWidth - 1
	bodyLines := boxLines - frameLines
	status := self.content.Status()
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
	rows := self.content.Draw(interior, max(1, bodyLines))
	joints := JointsOf(self.content)
	lineJoints := make([]int, 0, len(joints.Columns))
	for _, column := range joints.Columns {
		lineJoints = append(lineJoints, column+1)
	}
	bottomJoints := lineJoints
	if hasRule {
		bottomJoints = nil
	}
	header, bottom := borders(self.content.Title(), status, borderWidth, lineJoints, bottomJoints)
	frame.WriteString(inset)
	frame.WriteString(header)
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
		frame.WriteString(nextRow)
		frame.WriteString(inset)
		frame.WriteString(left)
		frame.WriteString(padding)
		frame.WriteString(fit(rowAt(rows, index), interior))
		frame.WriteString(right)
	}
	if hasRule {
		frame.WriteString(nextRow)
		frame.WriteString(inset)
		frame.WriteString(style.Border("├" + rule(borderWidth, 0, lineJoints, "┴") + "┤"))
	}
	if len(footer) > 0 {
		for _, row := range footer {
			frame.WriteString(nextRow)
			frame.WriteString(inset)
			frame.WriteString(side)
			frame.WriteByte(' ')
			frame.WriteString(fit(row, interior))
			frame.WriteString(side)
		}
	}
	frame.WriteString(nextRow)
	frame.WriteString(inset)
	frame.WriteString(bottom)
	return frame.String()
}

func rowAt(rows []string, index int) string {
	if index < len(rows) {
		return rows[index]
	}
	return ""
}

func fit(row string, columns int) string {
	row = width.Elide(row, columns)
	return row + strings.Repeat(" ", max(0, columns-width.Of(row)))
}

func borders(title string, status string, columns int, topJoints []int, bottomJoints []int) (string, string) {
	room := columns - labelPadding - ruleEdge
	bottom := style.Border("╰" + rule(columns, 0, bottomJoints, "┴") + "╯")
	if room < 1 {
		return style.Border("╭" + rule(columns, 0, topJoints, "┬") + "╮"), bottom
	}
	edge := strings.Repeat("─", ruleEdge)
	title = width.Elide(style.Accent(title), room)
	left := style.Border("╭"+edge) + " " + title + " "
	start := labelPadding + width.Of(title)
	tail := columns - start
	if status != "" {
		status = width.Elide(status, room)
		lead := columns - labelPadding - width.Of(status)
		bottom = style.Border("╰"+rule(lead, 0, bottomJoints, "┴")) + " " + status + " " + style.Border(edge+"╯")
	}
	return left + style.Border(rule(tail, start, topJoints, "┬")+"╮"), bottom
}

func rule(count int, start int, joints []int, joint string) string {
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
