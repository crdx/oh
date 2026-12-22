package command

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/tool/protocol"
	"crdx.org/oh/pkg/ui/width"
)

const (
	pictureStatePrefix = "picture:"
	colourReset        = "\x1b[0m"
)

var colourCode = regexp.MustCompile(`\x1b\[[0-9;:]*m`)

type picture struct {
	Title string   `json:"title"`
	Rows  []string `json:"rows"`
}

type rememberingCanvas struct {
	Canvas

	latest *picture
}

func (self *rememberingCanvas) Show(title string, rows []string) {
	self.latest = &picture{Title: title, Rows: rows}
	self.Canvas.Show(title, rows)
}

func (self *rememberingCanvas) state() (json.RawMessage, error) {
	if self.latest == nil {
		return nil, nil
	}
	return json.Marshal(self.latest)
}

func restorePicture(canvas Canvas) tool.Restorer {
	return func(state json.RawMessage) error {
		var latest picture
		if err := json.Unmarshal(state, &latest); err != nil {
			return err
		}
		canvas.Show(latest.Title, latest.Rows)
		return nil
	}
}

func canvasFor(call execution) (int, int, func(frame protocol.Frame) error) {
	if call.Canvas == nil {
		return 0, 0, nil
	}
	columns, lines := call.Canvas.Size()
	return columns, lines, func(frame protocol.Frame) error {
		if strings.ContainsFunc(frame.Title, unicode.IsControl) {
			return errors.New(titleControl)
		}
		rows := strings.Split(strings.TrimPrefix(strings.TrimSuffix(frame.Text, "\n"), "\n"), "\n")
		if err := fits(rows, columns, lines); err != nil {
			return err
		}
		call.Canvas.Show(cmp.Or(strings.TrimSpace(frame.Title), call.Name), withColoursClosed(rows))
		return nil
	}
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
