package layer

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"crdx.org/oh/pkg/ui/ansi"
	"crdx.org/oh/pkg/ui/canvas"
	"crdx.org/oh/pkg/ui/overlay"
	"crdx.org/oh/pkg/ui/style"
)

const (
	panelColumns = 34
	panelLines   = 15
	panelGap     = 1

	minimumBoxColumns   = 5
	minimumDraftColumns = 20

	minimumTimedDuration = 5 * time.Second
	clockUnit            = time.Second
)

type Panel struct {
	updates chan struct{}

	mutex       sync.Mutex
	frames      []canvas.Content
	firstFrames []int
	first       int
	position    int
	interval    time.Duration
	isLooping   bool
	pausedAfter time.Duration
	startedAt   time.Time
	refreshAt   time.Time
	isOpen      bool
	isConcealed bool
}

func NewPanel() *Panel {
	return &Panel{updates: make(chan struct{}, 1)}
}

func (*Panel) GetSize() (int, int) {
	return panelColumns, panelLines
}

func (self *Panel) Show(title string, frames [][]string, interval time.Duration) {
	self.show(title, frames, interval, false)
}

func (self *Panel) Loop(title string, frames [][]string, interval time.Duration) {
	self.show(title, frames, interval, len(frames) > 1)
}

func (self *Panel) show(title string, frames [][]string, interval time.Duration, isLooping bool) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	self.first = len(self.frames)
	for _, rows := range frames {
		self.frames = append(self.frames, canvas.New(title, rows))
	}
	self.position = len(self.frames) - 1
	self.firstFrames = append(self.firstFrames, self.first)
	if interval > 0 {
		self.position = self.first
	}
	self.interval = interval
	self.isLooping = isLooping
	self.pausedAfter = 0
	self.startedAt = time.Time{}
	self.refreshAt = time.Time{}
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

func (self *Panel) stepFrame(distance int) bool {
	return self.step(func() int { return (self.position + distance + len(self.frames)) % len(self.frames) })
}

func (self *Panel) stepDrawing(distance int) bool {
	return self.step(func() int {
		stops := self.firstFrames
		if last := len(self.frames) - 1; last > self.first {
			stops = append(slices.Clone(stops), last)
		}
		index, isStop := slices.BinarySearch(stops, self.position)
		if distance > 0 && !isStop {
			distance--
		}
		return stops[(index+distance+len(stops))%len(stops)]
	})
}

func (self *Panel) step(destination func() int) bool {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	if !self.isShown() || len(self.frames) == 0 {
		return false
	}
	if self.isPlaying() {
		return true
	}
	self.position = destination()
	self.halt()
	return true
}

func (self *Panel) reset() bool {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	if !self.isShown() {
		return false
	}
	self.position = len(self.frames) - 1
	self.halt()
	return true
}

func (self *Panel) halt() {
	self.interval = 0
	self.refreshAt = time.Time{}
}

func (self *Panel) conceal(isConcealed bool) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	self.isConcealed = isConcealed
}

func (self *Panel) advanceFrame(now time.Time) (canvas.Content, bool) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	if !self.isShown() {
		self.pause(now)
		return canvas.Content{}, false
	}
	if len(self.frames) == 0 {
		return canvas.New(emptyTitle, nil), true
	}
	if self.interval > 0 {
		self.play(now)
	}
	frame := self.frames[self.position]
	if self.isPlaying() && self.isTimed() {
		playTime, wholeTime := self.measurePlayTime(now), self.measureWholeTime()
		progress := style.Dim(fmt.Sprintf(playProgress, formatClockTime(playTime), formatClockTime(wholeTime)))
		return frame.WithProgress(progress), true
	}
	paint := style.Accent
	if self.isPlaying() || self.position == len(self.frames)-1 {
		paint = style.Dim
	}
	return frame.WithProgress(paint(fmt.Sprintf(frameProgress, self.position+1, len(self.frames)))), true
}

func (self *Panel) pause(now time.Time) {
	if !self.startedAt.IsZero() {
		self.pausedAfter = self.measureElapsed(now)
	}
	self.startedAt = time.Time{}
	self.refreshAt = time.Time{}
}

func (self *Panel) play(now time.Time) {
	if self.startedAt.IsZero() {
		self.startedAt = now.Add(-self.pausedAfter)
	}
	last := len(self.frames) - 1
	playTime := self.measurePlayTime(now)
	turns := int(playTime / self.interval)
	self.position = min(self.first+turns, last)
	self.refreshAt = time.Time{}
	if !self.isPlaying() {
		return
	}
	refreshAfter := time.Duration(turns+1) * self.interval
	if self.isTimed() {
		refreshAfter = min(refreshAfter, playTime.Truncate(clockUnit)+clockUnit)
	}
	self.refreshAt = self.startedAt.Add(self.measureElapsed(now) - playTime + refreshAfter)
}

func (self *Panel) isPlaying() bool {
	return self.interval > 0 && (self.isLooping || self.position < len(self.frames)-1)
}

func (self *Panel) measurePlayTime(now time.Time) time.Duration {
	if self.isLooping {
		return self.measureElapsed(now) % self.measureWholeTime()
	}
	return self.measureElapsed(now)
}

func (self *Panel) measureElapsed(now time.Time) time.Duration {
	return max(0, now.Sub(self.startedAt))
}

func (self *Panel) measureWholeTime() time.Duration {
	turns := len(self.frames) - 1 - self.first
	if self.isLooping {
		turns++
	}
	return time.Duration(turns) * self.interval
}

func (self *Panel) isTimed() bool {
	return self.measureWholeTime() >= minimumTimedDuration
}

func formatClockTime(duration time.Duration) string {
	hours, minutes, seconds := int(duration.Hours()), int(duration.Minutes())%60, int(duration.Seconds())%60
	if hours > 0 {
		return fmt.Sprintf("%d:%02d:%02d", hours, minutes, seconds)
	}
	return fmt.Sprintf("%d:%02d", minutes, seconds)
}

func (self *Panel) getNextRefresh() time.Time {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	return self.refreshAt
}

func (self *Panel) isShown() bool {
	return self.isOpen && !self.isConcealed
}

func drawPanel(frame canvas.Content, columns int, lines int) (string, int) {
	boxColumns, boxLines := measurePanelBox(columns, lines)
	inset := ""
	if columns > boxColumns {
		inset = ansi.MoveRight(columns - boxColumns)
	}
	rows := overlay.New(frame).RenderBox(boxColumns, boxLines)
	return inset + strings.Join(rows, ansi.NextRow+inset), boxLines
}

func measurePanelBox(columns int, lines int) (int, int) {
	boxColumns, boxLines := overlay.Around(panelColumns+canvas.RightPadding, panelLines)
	room := max(minimumBoxColumns, columns/2, columns-panelGap-minimumDraftColumns)
	return min(boxColumns, room, columns), min(boxLines, lines)
}

func countDraftColumnsBeside(columns int, lines int) int {
	boxColumns, _ := measurePanelBox(columns, lines)
	return max(1, columns-boxColumns-panelGap)
}
