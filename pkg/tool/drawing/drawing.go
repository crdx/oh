package drawing

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"crdx.org/oh/pkg/ui/width"
)

const (
	MinimumInterval = 50
	MaximumInterval = 60_000

	colourReset = "\x1b[0m"
)

var colourCode = regexp.MustCompile(`\x1b\[[0-9;:]*m`)

type Canvas interface {
	GetSize() (columns int, lines int)
	Show(title string, frames [][]string, interval time.Duration)
	Loop(title string, frames [][]string, interval time.Duration)
}

type Picture struct {
	Title     string
	Frames    []string
	Interval  int
	IsLooping bool
}

type savedPicture struct {
	Title   string     `json:"title"`
	Earlier [][]string `json:"earlier,omitempty"`
	Rows    []string   `json:"rows"`
}

type Pen struct {
	canvas   Canvas
	hasDrawn atomic.Bool
}

func NewPen(canvas Canvas) *Pen {
	return &Pen{canvas: canvas}
}

func (self *Pen) Size() (int, int) {
	return self.canvas.GetSize()
}

func (self *Pen) Draw(picture Picture) (json.RawMessage, error) {
	frames, err := self.framesOf(picture)
	if err != nil {
		return nil, err
	}
	last := len(frames) - 1
	state, err := json.Marshal(savedPicture{Title: picture.Title, Earlier: frames[:last], Rows: frames[last]})
	if err != nil {
		return nil, err
	}
	self.hasDrawn.Store(true)
	show := self.canvas.Show
	if picture.IsLooping {
		show = self.canvas.Loop
	}
	show(picture.Title, frames, time.Duration(picture.Interval)*time.Millisecond)
	return state, nil
}

func (self *Pen) Restore(state json.RawMessage) error {
	if self.hasDrawn.Load() {
		return nil
	}
	var picture savedPicture
	if err := json.Unmarshal(state, &picture); err != nil {
		return err
	}
	self.canvas.Show(picture.Title, append(picture.Earlier, picture.Rows), 0)
	return nil
}

func (self *Pen) framesOf(picture Picture) ([][]string, error) {
	if strings.ContainsFunc(picture.Title, unicode.IsControl) {
		return nil, errors.New(titleControl)
	}
	if len(picture.Frames) == 0 {
		return nil, errors.New(noFrames)
	}
	isAnimation := len(picture.Frames) > 1
	if isAnimation && (picture.Interval < MinimumInterval || picture.Interval > MaximumInterval) {
		return nil, fmt.Errorf(intervalOutOfRange, picture.Interval, MinimumInterval, MaximumInterval)
	}
	columns, lines := self.canvas.GetSize()
	frames := make([][]string, len(picture.Frames))
	for index, text := range picture.Frames {
		rows := strings.Split(strings.TrimPrefix(strings.TrimSuffix(text, "\n"), "\n"), "\n")
		err := fits(rows, columns, lines)
		switch {
		case err != nil && isAnimation:
			return nil, fmt.Errorf(inFrame, index+1, err)
		case err != nil:
			return nil, err
		}
		frames[index] = withColoursClosed(rows)
	}
	return frames, nil
}

func fits(rows []string, columns int, lines int) error {
	if len(rows) > lines {
		return fmt.Errorf(frameTooTall, len(rows), columns, lines)
	}
	for index, row := range rows {
		plainRow := colourCode.ReplaceAllString(row, "")
		if strings.ContainsFunc(plainRow, unicode.IsControl) {
			return fmt.Errorf(frameControl, index+1)
		}
		if rowWidth := width.Of(plainRow); rowWidth > columns {
			return fmt.Errorf(frameTooWide, index+1, rowWidth, columns, lines)
		}
	}
	return nil
}

func withColoursClosed(rows []string) []string {
	closedRows := make([]string, len(rows))
	openCodes := ""
	for index, row := range rows {
		closedRows[index] = openCodes + row
		for _, code := range colourCode.FindAllString(row, -1) {
			if code == colourReset || code == "\x1b[m" {
				openCodes = ""
				continue
			}
			openCodes += code
		}
		if colourCode.MatchString(closedRows[index]) {
			closedRows[index] += colourReset
		}
	}
	return closedRows
}
