package painter

import (
	"strings"

	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/pkg/strutil"
)

const (
	liveTextFraction = 64
	liveTextStepCap  = 64
)

type liveText struct {
	streamingMode output.StreamingMode
	arrivedText   strings.Builder
	drawnBytes    int
	cleanBytes    int
	drawnRowCount int
	isTailHidden  bool
}

func (self *liveText) Len() int {
	return self.arrivedText.Len()
}

func (self *liveText) String() string {
	return self.arrivedText.String()
}

func (self *liveText) GetText() string {
	text := self.arrivedText.String()
	self.cleanBytes = strutil.MeasureControlFree(text, self.cleanBytes)
	if self.cleanBytes == len(text) {
		return text
	}

	return strutil.StripControl(text)
}

func (self *liveText) Write(text string) {
	_, _ = self.arrivedText.WriteString(text)
}

func (self *liveText) Reset() {
	self.arrivedText.Reset()
	self.drawnBytes = 0
	self.cleanBytes = 0
	self.drawnRowCount = 0
	self.isTailHidden = false
}

func (self *liveText) MarkDrawn() {
	self.drawnBytes = self.arrivedText.Len()
}

func (self *liveText) CountRowsWithoutLast(rowCount int) int {
	return min(max(rowCount-1, self.drawnRowCount), rowCount)
}

func (self *liveText) MarkRowsDrawn(rowCount int, isTailHidden bool) {
	self.drawnRowCount = rowCount
	self.isTailHidden = isTailHidden
	self.MarkDrawn()
}

func (self *liveText) IsDue() bool {
	if self.streamingMode != output.StreamingModePaced {
		return self.Len() > self.drawnBytes
	}

	return self.Len()-self.drawnBytes >= self.measureStep()
}

func (self *liveText) IsOwed() bool {
	return self.drawnBytes < self.Len() || self.isTailHidden
}

func (self *liveText) measureStep() int {
	return min(max(self.Len()/liveTextFraction, 1), liveTextStepCap)
}
