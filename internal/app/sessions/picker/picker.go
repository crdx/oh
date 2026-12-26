package picker

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"crdx.org/oh/internal/app/menu"
	"crdx.org/oh/internal/app/segment/fastMode"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/internal/util/pathutil"
	"crdx.org/oh/pkg/session"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/table"
	"crdx.org/oh/pkg/ui/width"
)

const (
	animalColumn        = 20
	workspaceColumn     = 20
	modelColumn         = 20
	messageColumn       = 8
	lengthColumn        = 6
	sizeColumn          = 5
	roomForSize         = 80
	lastMessageColumn   = 12
	roomForModel        = 100
	deleteKeyName       = "del"
	deletePromptKeyName = "delete"
	markWidth           = 2
	unknownSize         = "—"
	belowMegabyte       = "<1M"
	megabyte            = 1 << 20
	gigabyte            = 1 << 30
)

type Session struct {
	Name             string
	WorkspaceDir     string
	StartedAt        time.Time
	TouchedAt        time.Time
	Title            string
	Model            string
	ModelID          string
	Effort           string
	MessageCount     int
	Bytes            int64
	IsRunning        bool
	IsFast           bool
	IsOtherWorkspace bool
}

func (self *Session) CountMessages() int { return self.MessageCount }

type Store struct {
	Sessions []*Session
	Delete   func(*Session) error
	Read     func(*Session, int) ([]string, error)
	Measure  func(*Session) int64
}

func Choose(store Store, terminal *os.File, alternateScreen *menu.AlternateScreen) (*Session, error) {
	rows := &sessionList{store: store}
	rows.openFirstPopulatedView()

	chosenIndex, err := alternateScreen.Choose(rows, terminal)
	if err != nil {
		return nil, err
	}
	return rows.choose(chosenIndex)
}

type sessionList struct {
	store                Store
	sizeMeasurements     map[*Session]struct{}
	workspaceRows        []*Session
	isWorkspaceRowsReady bool
	isAllWorkspacesView  bool
}

func (self *sessionList) Len() int { return len(self.listRows()) }

func (self *sessionList) IsChoosable(index int) bool {
	storedSession := self.at(index)
	return !storedSession.IsRunning && !storedSession.IsOtherWorkspace
}

func (self *sessionList) IsReachable(index int) bool {
	return self.IsChoosable(index) || self.canRead()
}

func (self *sessionList) Adjust(int, int) {}

func (self *sessionList) SwitchScope() bool {
	self.isAllWorkspacesView = !self.isAllWorkspacesView
	return true
}

func (self *sessionList) ListKeyboardHelp(int) []menu.Shortcut {
	return []menu.Shortcut{
		{Key: "tab", Description: tr.PickerScopeAction},
		{Key: "enter", Description: tr.PickerPreviewAction},
		{Key: deleteKeyName, Description: tr.PickerDeleteAction},
		{Key: "q", Description: tr.PickerQuitAction},
	}
}

func (self *sessionList) BuildRemoval(index int, keypress key.Key) (menu.Removal, bool) {
	movedSession := self.at(index)
	if movedSession.IsRunning {
		return menu.Removal{}, false
	}

	if !isDeleteKey(keypress) {
		return menu.Removal{}, false
	}

	return self.buildDeletion(index, movedSession)
}

func (self *sessionList) BuildPreview(index int, keypress key.Key) (menu.Preview, bool) {
	if keypress.Code != key.Enter || !self.canRead() {
		return menu.Preview{}, false
	}

	readSession := self.at(index)

	preview := menu.Preview{
		Title: formatPreviewTitle(readSession),
		Read:  func(room int) ([]string, error) { return self.store.Read(readSession, room) },
	}
	if readSession.IsOtherWorkspace {
		preview.UnavailableLabel = tr.OtherWorkspaceLabel
		preview.UnavailableMessage = fmt.Sprintf(tr.OtherWorkspaceMessage, pathutil.Shorten(readSession.WorkspaceDir))
	}

	return preview, true
}

func formatPreviewTitle(readSession *Session) string {
	return formatSessionAnimal(readSession) + "  " + formatSessionTitle(readSession)
}

func isDeleteKey(keypress key.Key) bool {
	return keypress.Code == key.Delete
}

func (self *sessionList) GetText(index int) string {
	return self.at(index).JoinText()
}

func (self *Session) JoinText() string {
	mode := ""
	if self.IsFast {
		mode = "fast"
	}

	return strings.Join([]string{
		self.Name,
		self.Title,
		self.Model,
		self.ModelID,
		self.Effort,
		self.WorkspaceDir,
		mode,
	}, " ")
}

func (self *sessionList) RenderColumnHeader(room int) string {
	return buildSessionTable(self.chooseAgentColumn(), self.isAllWorkspacesView).RenderHeader(room)
}

func (self *sessionList) RenderRow(index int, isChosen bool, room int) string {
	storedSession := self.at(index)
	self.measure(storedSession, room)
	line := renderRowInView(storedSession, isChosen, room, self.isAllWorkspacesView)

	switch {
	case storedSession.IsOtherWorkspace:
		return style.OtherWorkspaceSession.Over(line)
	case storedSession.IsRunning:
		return style.RunningSession.Over(line)
	}

	return style.Answer.Over(line)
}

func (self *sessionList) measure(storedSession *Session, room int) {
	if self.store.Measure == nil || room > 0 && room < roomForSize {
		return
	}
	_, hasMeasurement := self.sizeMeasurements[storedSession]
	if storedSession.Bytes > 0 || hasMeasurement {
		return
	}
	if self.sizeMeasurements == nil {
		self.sizeMeasurements = make(map[*Session]struct{})
	}
	storedSession.Bytes = self.store.Measure(storedSession)
	self.sizeMeasurements[storedSession] = struct{}{}
}

func (self *sessionList) canRead() bool {
	return self.store.Read != nil
}

func (self *sessionList) buildDeletion(index int, movedSession *Session) (menu.Removal, bool) {
	if self.store.Delete == nil {
		return menu.Removal{}, false
	}

	return menu.Removal{
		Prompt:   fmt.Sprintf(tr.DeletePrompt, deletePromptKeyName, movedSession.Name),
		Progress: tr.DeleteProgress,
		Perform:  func() error { return self.store.Delete(movedSession) },
		Apply:    func() { self.forget(index) },
	}, true
}

func (self *sessionList) forget(index int) {
	self.store.Sessions = deleteSession(self.store.Sessions, self.at(index))
	self.isWorkspaceRowsReady = false
}

func deleteSession(sessions []*Session, deletedSession *Session) []*Session {
	index := slices.Index(sessions, deletedSession)
	if index < 0 {
		return sessions
	}

	return slices.Delete(sessions, index, index+1)
}

func (self *sessionList) listRows() []*Session {
	if self.isAllWorkspacesView {
		return self.store.Sessions
	}
	if !self.isWorkspaceRowsReady {
		self.workspaceRows = self.workspaceRows[:0]
		for _, storedSession := range self.store.Sessions {
			if !storedSession.IsOtherWorkspace {
				self.workspaceRows = append(self.workspaceRows, storedSession)
			}
		}
		self.isWorkspaceRowsReady = true
	}
	return self.workspaceRows
}

func (self *sessionList) openFirstPopulatedView() {
	self.isAllWorkspacesView = self.Len() == 0
}

func (self *sessionList) at(index int) *Session { return self.listRows()[index] }

func (self *sessionList) chooseAgentColumn() string {
	if !self.isAllWorkspacesView {
		return tr.AgentColumn
	}

	return fmt.Sprintf(tr.AgentColumnQualified, tr.AllWorkspacesQualifier)
}

func (self *sessionList) choose(index int) (*Session, error) {
	chosenSession := self.at(index)
	if chosenSession.IsOtherWorkspace {
		return nil, fmt.Errorf(tr.OtherWorkspaceError, chosenSession.Name)
	}

	return chosenSession, nil
}

func buildSessionTable(agentTitle string, isWorkspaceShown bool) *table.Table {
	columns := []table.Column{
		{Title: strings.Repeat(" ", markWidth) + agentTitle, Width: markWidth + animalColumn},
	}
	if isWorkspaceShown {
		columns = append(columns, table.Column{Title: tr.WorkspaceColumn, Width: workspaceColumn})
	}
	columns = append(columns,
		table.Column{Title: tr.TitleColumn, IsFlex: true},
		table.Column{Title: tr.ModelColumn, Width: modelColumn, MinRoom: roomForModel},
		table.Column{Title: tr.EffortColumn, Width: fitTitle(tr.EffortColumn, menu.EffortColumn), Align: table.Right, MinRoom: roomForModel},
		table.Column{Title: tr.MessagesColumn, Width: fitTitle(tr.MessagesColumn, messageColumn), Align: table.Right},
		table.Column{Title: tr.SizeColumn, Width: fitTitle(tr.SizeColumn, sizeColumn), Align: table.Right, MinRoom: roomForSize},
		table.Column{Title: tr.LengthColumn, Width: fitTitle(tr.LengthColumn, lengthColumn), Align: table.Right},
		table.Column{Title: tr.LastMessageColumn, Width: fitTitle(tr.LastMessageColumn, lastMessageColumn), Align: table.Right},
	)

	return table.New(columns...)
}

func fitTitle(title string, minimum int) int {
	return max(minimum, width.Of(title))
}

func renderRowInView(storedSession *Session, isChosen bool, room int, isWorkspaceShown bool) string {
	cells := []string{menu.RenderMark(isChosen) + " " + formatSessionAnimal(storedSession)}
	if isWorkspaceShown {
		cells = append(cells, filepath.Base(storedSession.WorkspaceDir))
	}
	cells = append(cells,
		formatSessionTitle(storedSession),
		formatSessionModel(storedSession),
		strutil.OrDash(storedSession.Effort),
		strconv.Itoa(storedSession.CountMessages()),
		FormatSize(storedSession.Bytes),
		util.FormatCoarseDuration(storedSession.TouchedAt.Sub(storedSession.StartedAt)),
		util.FormatAgo(storedSession.TouchedAt),
	)

	return buildSessionTable(tr.AgentColumn, isWorkspaceShown).RenderRow(cells, room)
}

func formatSessionModel(storedSession *Session) string {
	name := strutil.OrDash(storedSession.Model)
	if storedSession.IsFast {
		return fastMode.GetMark(true) + " " + name
	}

	return name
}

func FormatSize(bytes int64) string {
	switch {
	case bytes <= 0:
		return unknownSize
	case bytes < megabyte:
		return belowMegabyte
	}

	megabytes := roundToNearest(bytes, megabyte)
	if megabytes < gigabyte/megabyte {
		return strconv.FormatInt(megabytes, 10) + "M"
	}

	return strconv.FormatInt(roundToNearest(bytes, gigabyte), 10) + "G"
}

func roundToNearest(bytes int64, unit int64) int64 {
	return (bytes + unit/2) / unit
}

func formatSessionAnimal(storedSession *Session) string {
	emoji := session.GetEmoji(storedSession.Name)
	if emoji == "" {
		return storedSession.Name
	}

	return emoji + " " + storedSession.Name
}

func formatSessionTitle(storedSession *Session) string {
	if storedSession.Title == "" {
		return tr.UntitledSession
	}

	return strings.ReplaceAll(storedSession.Title, "\n", " ")
}
