package subagentview

import (
	"errors"
	"os"

	"crdx.org/oh/internal/app/preview"
	"crdx.org/oh/internal/app/store"
	"crdx.org/oh/internal/app/width"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/internal/money"
	"crdx.org/oh/pkg/session"
)

var ErrConversationGone = errors.New("that subagent's conversation is gone")

type View struct {
	Directory string
	Name      string
	Currency  money.Currency

	journal       os.FileInfo
	storedSession *store.Session
	workspace     *work.Space
	columns       int
	rows          []string
	options       preview.Options
}

func Read(directory string, name string, currency money.Currency, columns int) ([]string, error) {
	view := View{Directory: directory, Name: name, Currency: currency}
	if err := view.Refresh(); err != nil {
		return nil, err
	}
	return preview.DrawSession(view.storedSession, view.workspace, view.Currency, columns, preview.Options{}), nil
}

func (self *View) Refresh() error {
	if !session.Exists(self.Directory, self.Name) {
		return ErrConversationGone
	}
	journal, err := os.Stat(session.JournalPath(self.Directory, self.Name))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if self.storedSession != nil && sameJournal(self.journal, journal) {
		return nil
	}
	storedSession, err := store.Read(self.Directory, self.Name)
	if err != nil {
		return err
	}
	self.journal = journal
	self.storedSession = storedSession
	self.workspace = work.At(storedSession.Meta.WorkspaceDir)
	self.rows = nil
	return nil
}

func sameJournal(previous os.FileInfo, current os.FileInfo) bool {
	if previous == nil || current == nil {
		return previous == current
	}
	return os.SameFile(previous, current) && previous.Size() == current.Size() && previous.ModTime().Equal(current.ModTime())
}

func (self *View) Rows(columns int, options preview.Options) []string {
	if self.rows == nil || columns != self.columns || options != self.options {
		self.rows = fitRows(preview.DrawSession(self.storedSession, self.workspace, self.Currency, columns, options), columns)
		self.columns = columns
		self.options = options
	}
	return self.rows
}

func fitRows(rows []string, columns int) []string {
	var result []string
	start := 0
	for index, row := range rows {
		if width.Of(row) <= columns {
			continue
		}
		result = append(result, rows[start:index]...)
		result = append(result, width.Texts(width.Fold(row, columns))...)
		start = index + 1
	}
	if start == 0 {
		return rows
	}
	return append(result, rows[start:]...)
}
