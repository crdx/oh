package layer

import (
	"time"

	"crdx.org/oh/pkg/ui/ansi"
	"crdx.org/oh/pkg/ui/canvas"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/overlay"
)

type Surface interface {
	Sync(draw func())
	GetColumns() int
	GetOverlaySize() (columns int, lines int)
	ShowOverlay(frame overlay.Frame)
	CloseOverlay()
}

type Stack struct {
	dialog *overlay.Dialog
	origin string
	panel  *Panel
}

func NewStack(panel *Panel) Stack {
	return Stack{panel: panel}
}

func (self *Stack) Open(content overlay.Content, origin string) {
	self.dialog = overlay.New(content)
	self.origin = origin
}

func (self *Stack) Close(surface Surface) {
	if self.dialog == nil {
		return
	}
	self.dialog = nil
	self.origin = ""
	surface.CloseOverlay()
}

func (self *Stack) HandlesKeys() bool {
	return self.dialog != nil
}

func (self *Stack) IsFrom(origin string) bool {
	return self.dialog != nil && self.origin == origin
}

func (self *Stack) Press(surface Surface, keypress key.Key) {
	if self.dialog != nil && self.dialog.Apply(keypress) {
		self.Close(surface)
	}
}

func (self *Stack) GetUpdates() <-chan struct{} {
	if self.panel == nil {
		return nil
	}
	return self.panel.updates
}

func (self *Stack) TogglePanel() {
	if self.panel != nil {
		self.panel.toggle()
	}
}

func (self *Stack) StepPanelFrame(distance int) bool {
	return self.dialog == nil && self.panel != nil && self.panel.stepFrame(distance)
}

func (self *Stack) StepPanelDrawing(distance int) bool {
	return self.dialog == nil && self.panel != nil && self.panel.stepDrawing(distance)
}

func (self *Stack) ResetPanel() bool {
	return self.dialog == nil && self.panel != nil && self.panel.reset()
}

func (self *Stack) ConcealPanel(isConcealed bool) {
	if self.panel != nil {
		self.panel.conceal(isConcealed)
	}
}

func (self *Stack) Draw(surface Surface, now time.Time, drawBeneath func(draftColumns int)) {
	columns := surface.GetColumns()
	frame, isPanelShown := self.getPanelFrame(now)
	if self.dialog == nil && !isPanelShown {
		surface.CloseOverlay()
		drawBeneath(columns)
		return
	}
	if self.dialog != nil {
		self.dialog.Refresh(now)
	}
	surface.Sync(func() {
		if !isPanelShown {
			drawBeneath(columns)
			surface.ShowOverlay(self.dialog.BuildOverlay(surface.GetOverlaySize()))
			return
		}
		drawBeneath(countDraftColumnsBeside(surface.GetOverlaySize()))
		self.drawPanel(surface, frame)
	})
}

func (self *Stack) RefreshNow(now time.Time) {
	if self.dialog != nil {
		self.dialog.RefreshNow(now)
	}
}

func (self *Stack) GetNextRefresh() time.Time {
	var dialogAt, panelAt time.Time
	if self.dialog != nil {
		dialogAt = self.dialog.GetNextRefresh()
	}
	if self.panel != nil {
		panelAt = self.panel.getNextRefresh()
	}
	if dialogAt.IsZero() || !panelAt.IsZero() && panelAt.Before(dialogAt) {
		return panelAt
	}
	return dialogAt
}

func (self *Stack) getPanelFrame(now time.Time) (canvas.Content, bool) {
	if self.panel == nil {
		return canvas.Content{}, false
	}
	return self.panel.advanceFrame(now)
}

func (self *Stack) drawPanel(surface Surface, frame canvas.Content) {
	columns, lines := surface.GetOverlaySize()
	panel, boxLines := drawPanel(frame, columns, lines)
	if self.dialog == nil {
		surface.ShowOverlay(overlay.Frame{Text: panel, Lines: lines, KeepsCursor: true})
		return
	}
	dialog := self.dialog.BuildOverlay(columns, lines)
	surface.ShowOverlay(overlay.Frame{Text: panel + "\r" + ansi.MoveUp(max(1, boxLines-1)) + dialog.Text, Lines: lines})
}
