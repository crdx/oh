package command

import (
	"cmp"
	"encoding/json"
	"strings"

	"crdx.org/oh/pkg/tool/drawing"
	"crdx.org/oh/pkg/tool/protocol"
)

const pictureStatePrefix = "picture:"

type sketch struct {
	pen   *drawing.Pen
	state json.RawMessage
}

func (self *sketch) getSize() (int, int) {
	if self.pen == nil {
		return 0, 0
	}
	return self.pen.Size()
}

func (self *sketch) drawFor(toolName string) func(picture protocol.Picture) error {
	if self.pen == nil {
		return nil
	}
	return func(picture protocol.Picture) error {
		picture.Title = cmp.Or(strings.TrimSpace(picture.Title), toolName)
		state, err := self.pen.Draw(drawing.Picture{Title: picture.Title, Frames: picture.Frames, Interval: picture.Interval})
		if err != nil {
			return err
		}
		self.state = state
		return nil
	}
}
