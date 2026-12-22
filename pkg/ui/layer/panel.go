package layer

import (
	"strings"
	"sync"

	"crdx.org/oh/pkg/ui/ansi"
	"crdx.org/oh/pkg/ui/canvas"
	"crdx.org/oh/pkg/ui/overlay"
)

const (
	panelColumns = 34
	panelLines   = 15
	panelGap     = 1

	minimumBoxColumns   = 5
	minimumDraftColumns = 20
)

type Panel struct {
	updates chan struct{}

	mutex       sync.Mutex
	picture     canvas.Content
	isOpen      bool
	isConcealed bool
}

func NewPanel() *Panel {
	return &Panel{updates: make(chan struct{}, 1), picture: canvas.New(emptyTitle, nil)}
}

func (*Panel) Size() (int, int) {
	return panelColumns, panelLines
}

func (self *Panel) Show(title string, rows []string) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	self.picture = canvas.New(title, rows)
	self.isOpen = true
	select {
	case self.updates <- struct{}{}:
	default:
	}
}

func (self *Panel) toggle() {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	if !self.isConcealed {
		self.isOpen = !self.isOpen
	}
}

func (self *Panel) conceal(isConcealed bool) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	self.isConcealed = isConcealed
}

func (self *Panel) shownPicture() (canvas.Content, bool) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	return self.picture, self.isOpen && !self.isConcealed
}

func panelFrame(picture canvas.Content, columns int, lines int) (string, int) {
	boxColumns, boxLines := panelBox(columns, lines)
	inset := ""
	if columns > boxColumns {
		inset = ansi.Right(columns - boxColumns)
	}
	rows := overlay.New(picture).Box(boxColumns, boxLines)
	return inset + strings.Join(rows, ansi.NextRow+inset), boxLines
}

func panelBox(columns int, lines int) (int, int) {
	boxColumns, boxLines := overlay.Around(panelColumns+canvas.RightPadding, panelLines)
	room := max(minimumBoxColumns, columns/2, columns-panelGap-minimumDraftColumns)
	return min(boxColumns, room, columns), min(boxLines, lines)
}

func draftColumnsBeside(columns int, lines int) int {
	boxColumns, _ := panelBox(columns, lines)
	return max(1, columns-boxColumns-panelGap)
}
