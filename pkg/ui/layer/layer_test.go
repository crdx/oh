package layer_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/layer"
	"crdx.org/oh/pkg/ui/overlay"
)

var now = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

type stubContent struct {
	keys      []key.Key
	refreshes int
	isLive    bool
	usesKeys  bool
}

func (*stubContent) GetTitle() string { return "Stub" }

func (*stubContent) GetStatus() string { return "" }

func (*stubContent) Draw(int, int) []string { return []string{"body"} }

func (self *stubContent) Apply(keypress key.Key) bool {
	self.keys = append(self.keys, keypress)
	return self.usesKeys
}

func (self *stubContent) Refresh(time.Time) { self.refreshes++ }

func (self *stubContent) IsLive() bool { return self.isLive }

type recordingSurface struct {
	columns int
	lines   int
	calls   []string
	frame   string
}

func (self *recordingSurface) GetColumns() int { return self.columns }

func (self *recordingSurface) Sync(draw func()) {
	self.calls = append(self.calls, "begin")
	draw()
	self.calls = append(self.calls, "end")
}

func (self *recordingSurface) GetOverlaySize() (int, int) { return self.columns, self.lines }

func (self *recordingSurface) ShowOverlay(frame overlay.Frame) {
	call := "overlay"
	if frame.KeepsCursor {
		call = "overlay beside the cursor"
	}
	self.calls = append(self.calls, call)
	self.frame = frame.Text
}

func (self *recordingSurface) CloseOverlay() { self.calls = append(self.calls, "close") }

func (self *recordingSurface) drawBeneath(columns int) {
	self.calls = append(self.calls, fmt.Sprintf("beneath in %d", columns))
}

func (self *recordingSurface) requireCalls(t *testing.T, want ...string) {
	t.Helper()

	if !slices.Equal(self.calls, want) {
		t.Errorf("got %q, want %q", self.calls, want)
	}
	self.calls = nil
}

func TestAnEmptyStackDrawsOnlyWhatIsBeneath(t *testing.T) {
	var stack layer.Stack
	surface := &recordingSurface{columns: 40, lines: 10}
	stack.Draw(surface, now, surface.drawBeneath)
	surface.requireCalls(t, "close", "beneath in 40")
	stack.Press(surface, key.Key{Code: key.Escape})
	stack.Close(surface)
	stack.RefreshNow(now)
	surface.requireCalls(t)
	if stack.HandlesKeys() || stack.IsFrom("") || !stack.GetNextRefresh().IsZero() {
		t.Error("an empty stack acted as if a dialog were open")
	}
}

func TestADialogIsDrawnOverWhatIsBeneathInOneUpdate(t *testing.T) {
	var stack layer.Stack
	surface := &recordingSurface{columns: 40, lines: 10}
	stack.Open(&stubContent{}, "/stub")
	stack.Draw(surface, now, surface.drawBeneath)
	surface.requireCalls(t, "begin", "beneath in 40", "overlay", "end")
	if !stack.HandlesKeys() || !stack.IsFrom("/stub") || stack.IsFrom("/other") {
		t.Error("the open dialog is not known by its origin")
	}
}

func TestADialogClosesOnlyOnAKeyItsContentLeaves(t *testing.T) {
	var stack layer.Stack
	surface := &recordingSurface{columns: 40, lines: 10}
	content := &stubContent{usesKeys: true}
	stack.Open(content, "")
	stack.Press(surface, key.Key{Code: key.Escape})
	surface.requireCalls(t)
	content.usesKeys = false
	stack.Press(surface, key.Key{Code: key.Escape})
	surface.requireCalls(t, "close")
	if stack.HandlesKeys() || len(content.keys) != 2 {
		t.Errorf("open: %v, the content saw %d keys", stack.HandlesKeys(), len(content.keys))
	}
}

func TestLiveContentSaysWhenItIsNextRefreshed(t *testing.T) {
	var stack layer.Stack
	content := &stubContent{isLive: true}
	stack.Open(content, "")
	stack.RefreshNow(now)
	if content.refreshes != 1 || !stack.GetNextRefresh().Equal(now.Add(time.Second)) {
		t.Errorf("refreshed %d times, next at %v", content.refreshes, stack.GetNextRefresh())
	}
}
