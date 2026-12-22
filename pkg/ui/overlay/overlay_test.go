package overlay

import (
	"slices"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/internal/app/vt"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

type stubContent struct {
	isLive    bool
	refreshes []time.Time
	title     string
	status    string
	lines     []string
	claimed   []key.Code
	drawn     [2]int
}

func (self *stubContent) Title() string  { return self.title }
func (self *stubContent) Status() string { return self.status }

func (self *stubContent) Draw(columns int, lines int) []string {
	self.drawn = [2]int{columns, lines}
	return self.lines
}

func (self *stubContent) Apply(keypress key.Key) bool {
	return slices.Contains(self.claimed, keypress.Code)
}

func (self *stubContent) Refresh(now time.Time) { self.refreshes = append(self.refreshes, now) }
func (self *stubContent) IsLive() bool          { return self.isLive }

func screen(t *testing.T, dialog *Dialog, columns int, lines int) []string {
	t.Helper()
	terminal := vt.New(columns, lines)
	if err := terminal.Play(dialog.Frame(columns, lines)); err != nil {
		t.Fatal(err)
	}
	return terminal.OnScreen()
}

func TestTheHostClosesOnACloseKeyTheContentLeaves(t *testing.T) {
	dialog := New(&stubContent{})
	for _, press := range []key.Key{
		{Code: key.Rune, Value: 'Q'},
		{Code: key.Rune, Value: 'q', Mod: key.Alt},
		{Code: key.Rune, Value: 'q', Mod: key.Ctrl},
		{Code: key.Rune, Value: 'w'},
		{Code: key.Enter},
	} {
		if dialog.Apply(press) {
			t.Errorf("%+v closed the dialog", press)
		}
	}
	for _, press := range []key.Key{{Code: key.Rune, Value: 'q'}, {Code: key.Escape}, {Code: key.Rune, Value: 'c', Mod: key.Ctrl}} {
		if !dialog.Apply(press) {
			t.Errorf("%+v left the dialog open", press)
		}
	}
	if New(&stubContent{claimed: []key.Code{key.Escape}}).Apply(key.Key{Code: key.Escape}) {
		t.Error("escape closed a dialog whose content used it")
	}
}

type progressContent struct {
	stubContent

	progress string
	meter    float64
}

func (self *progressContent) Progress() string { return self.progress }

func (self *progressContent) Meter() float64 { return self.meter }

func TestTheTopBorderEndsWithTheProgress(t *testing.T) {
	for _, test := range []struct {
		title    string
		progress string
		columns  int
		want     string
	}{
		{"Flipbook", "1/5", 39, "╭── Flipbook ────────────────── 1/5 ──╮"},
		{"Flipbook", "", 39, "╭── Flipbook ─────────────────────────╮"},
		{"Flipbook", "10/12", 24, "╭── Flipbo… ── 10/12 ──╮"},
		{"Flipbook", "1/5", 15, "╭── Flipbo… ──╮"},
	} {
		content := &progressContent{title: test.title, progress: test.progress}
		if got := style.Plain(New(content).Box(test.columns, 4)[0]); got != test.want {
			t.Errorf("got %q, want %q", got, test.want)
		}
	}
}

func TestTheBottomBorderFillsWithTheMeter(t *testing.T) {
	for _, test := range []struct {
		meter  float64
		status string
		want   string
	}{
		{0, "", "╰──────────╯"},
		{0.04, "", "╰──────────╯"},
		{0.05, "", "╰╾─────────╯"},
		{0.5, "", "╰━━━━━─────╯"},
		{0.99, "", "╰━━━━━━━━━╾╯"},
		{1, "", "╰━━━━━━━━━━╯"},
		{2, "", "╰━━━━━━━━━━╯"},
		{0.5, "ok", "╰──── ok ──╯"},
	} {
		content := &progressContent{status: test.status, meter: test.meter}
		if got := style.Plain(New(content).Box(12, 4)[3]); got != test.want {
			t.Errorf("%v: got %q, want %q", test.meter, got, test.want)
		}
	}
}

func TestTheHostDrawsTheTitleAndStatusAroundTheContent(t *testing.T) {
	content := &stubContent{title: "Title", status: "status", lines: []string{"first", "second"}}
	rows := screen(t, New(content), 40, 10)
	if content.drawn != [2]int{29, 6} {
		t.Fatalf("the content was asked for %v", content.drawn)
	}
	if !strings.Contains(rows[1], "╭── Title ") || !strings.Contains(rows[8], " status ──╯") || !strings.Contains(rows[2], "│ first") {
		t.Fatalf("got %q", rows)
	}
}

func TestAStatusTooWideForTheBorderSitsBelowARule(t *testing.T) {
	content := &stubContent{title: "Title", status: style.Failure(strings.Repeat("failure ", 8)), lines: []string{"first"}}
	rows := screen(t, New(content), 40, 14)
	if !strings.Contains(strings.Join(rows, "\n"), "├") || content.drawn[1] >= 10 {
		t.Fatalf("the status did not take rows of its own: %q", rows)
	}
	for _, row := range rows {
		if width.Of(row) > 40 {
			t.Fatalf("row %q overflowed", row)
		}
	}
}

func TestTheHostFitsEverySize(t *testing.T) {
	content := &stubContent{title: "A long title 🦥", status: "status 界", lines: []string{strings.Repeat("wide 界 ", 20)}}
	for _, columns := range []int{1, 2, 4, 5, 8, 18, 48} {
		for _, lines := range []int{1, 2, 3, 6, 20} {
			for _, row := range screen(t, New(content), columns, lines) {
				if width.Of(row) > columns {
					t.Fatalf("row %q overflowed %dx%d", row, columns, lines)
				}
			}
		}
	}
}

func TestTheHostRefreshesLiveContentOncePerInterval(t *testing.T) {
	content := &stubContent{isLive: true}
	dialog := New(content)
	start := time.Unix(100, 0)
	for _, at := range []time.Duration{0, 500 * time.Millisecond, time.Second, 1500 * time.Millisecond, 2 * time.Second} {
		dialog.Refresh(start.Add(at))
	}
	want := []time.Time{start.Add(time.Second), start.Add(2 * time.Second)}
	if !slices.Equal(content.refreshes, want) || !dialog.NextRefresh().Equal(start.Add(3*time.Second)) {
		t.Fatalf("refreshed at %v, next at %v", content.refreshes, dialog.NextRefresh())
	}
	still := &stubContent{}
	New(still).Refresh(start)
	if len(still.refreshes) != 0 || !New(still).NextRefresh().IsZero() {
		t.Fatal("the host refreshed content that is not live")
	}
}

type jointContent struct {
	stubContent

	joints Joints
}

func (self *jointContent) Joints() Joints { return self.joints }

func TestLinesInsideTheFrameJoinItsBorders(t *testing.T) {
	const interior = 29
	content := &jointContent{title: "T", lines: []string{strings.Repeat(" ", 20) + "│", strings.Repeat("─", interior)}}
	content.joints = Joints{Columns: []int{20}, Rules: []Rule{{Row: 1, Start: 0, End: interior}}}
	rows := screen(t, New(content), 40, 10)
	if !strings.Contains(rows[1], "─┬─") || !strings.Contains(rows[8], "─┴─") {
		t.Errorf("the vertical line did not join the borders: %q", rows)
	}
	if !strings.Contains(rows[3], "├──") || !strings.HasSuffix(strings.TrimRight(rows[3], " "), "─┤") {
		t.Errorf("the rule did not join the sides: %q", rows[3])
	}
	plain := &stubContent{title: "T", lines: []string{strings.Repeat(" ", 20) + "│"}}
	if joined := strings.Join(screen(t, New(plain), 40, 10), "\n"); strings.ContainsAny(joined, "┬┴├┤") {
		t.Errorf("a frame with no joints drew one: %q", joined)
	}
}

func TestTheBoxAroundASizeHasThatInterior(t *testing.T) {
	if columns, lines := Interior(Around(40, 20)); columns != 40 || lines != 20 {
		t.Errorf("got %dx%d", columns, lines)
	}
}

func TestTheInteriorIsTheSizeTheContentIsDrawnAt(t *testing.T) {
	for _, size := range [][2]int{{120, 40}, {80, 24}, {20, 6}, {6, 3}, {1, 1}} {
		content := &stubContent{}
		if rows := New(content).Box(size[0], size[1]); len(rows) != max(1, size[1]) {
			t.Errorf("%dx%d: drew %d rows", size[0], size[1], len(rows))
		}
		if columns, lines := Interior(size[0], size[1]); [2]int{columns, lines} != content.drawn {
			t.Errorf("%dx%d: interior %dx%d, content drawn at %dx%d", size[0], size[1], columns, lines, content.drawn[0], content.drawn[1])
		}
	}
}
