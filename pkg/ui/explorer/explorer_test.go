package explorer

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/overlay"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

const (
	running  = "Running"
	finished = "Finished"
)

type stubPane struct {
	key       string
	applied   []key.Code
	refreshes int
}

func (self *stubPane) Title() string  { return "pane " + self.key }
func (self *stubPane) Status() string { return "status " + self.key }

func (self *stubPane) Draw(columns int, lines int) []string {
	rows := make([]string, lines)
	rows[0] = fmt.Sprintf("%s %dx%d", self.key, columns, lines)
	return rows
}

func (self *stubPane) Apply(keypress key.Key) bool {
	self.applied = append(self.applied, keypress.Code)
	return keypress.Code == key.Up || keypress.Code == key.Down || keypress.Code == key.PageUp || keypress.Code == key.PageDown
}

func (self *stubPane) Refresh(time.Time) { self.refreshes++ }
func (self *stubPane) IsLive() bool      { return true }

type fixture struct {
	items  []Item
	opened []string
	panes  map[string]*stubPane
	acted  []string
	view   *View
}

func newFixture(t *testing.T, initial string, items ...Item) *fixture {
	t.Helper()
	self := &fixture{items: items, panes: map[string]*stubPane{}}
	self.view = New(Options{
		Title:       "Things",
		Empty:       "Nothing here.",
		InitialItem: initial,
		Items:       func() []Item { return slices.Clone(self.items) },
		Open: func(name string) overlay.Content {
			self.opened = append(self.opened, name)
			pane := &stubPane{key: name}
			self.panes[name] = pane
			return pane
		},
		Actions: []Action{{Letter: 'd', Run: func(name string) {
			self.acted = append(self.acted, name)
			self.items = slices.DeleteFunc(self.items, func(item Item) bool { return item.Key == name })
		}}},
	})
	return self
}

func (self *fixture) press(code key.Code) bool {
	return self.view.Apply(key.Key{Code: code})
}

func (self *fixture) letter(value rune) bool {
	return self.view.Apply(key.Key{Code: key.Rune, Value: value})
}

func threeItems() []Item {
	return []Item{
		{Key: "a", Heading: running, Label: "alpha", Status: "1s"},
		{Key: "b", Heading: running, Label: "bravo", Status: "2s"},
		{Key: "c", Heading: finished, Label: "charlie", Status: "3s"},
	}
}

func plainRows(rows []string) []string {
	plain := make([]string, len(rows))
	for index, row := range rows {
		plain[index] = style.Plain(row)
	}
	return plain
}

func TestItOpensOnTheInitialItemAndNamesItInTheTitle(t *testing.T) {
	self := newFixture(t, "b", threeItems()...)
	if got := self.view.Title(); got != "Things"+titleSeparator+"bravo" {
		t.Errorf("got title %q", got)
	}
	if got := self.view.Status(); got != "status b" {
		t.Errorf("got status %q", got)
	}
	if !slices.Equal(self.opened, []string{"b"}) {
		t.Errorf("opened %v", self.opened)
	}
	if !self.view.IsLive() {
		t.Error("the view should refresh its list")
	}
}

func TestAnUnknownInitialItemFallsBackToTheFirst(t *testing.T) {
	self := newFixture(t, "missing", threeItems()...)
	if !slices.Equal(self.opened, []string{"a"}) {
		t.Errorf("opened %v", self.opened)
	}
}

func TestUpAndDownChooseAndHomeAndEndJump(t *testing.T) {
	self := newFixture(t, "b", threeItems()...)
	for _, step := range []struct {
		code key.Code
		want string
	}{
		{key.Down, "c"},
		{key.Down, "c"},
		{key.Home, "a"},
		{key.Up, "a"},
		{key.End, "c"},
		{key.Up, "b"},
	} {
		if !self.press(step.code) {
			t.Fatalf("%v was not used", step.code)
		}
		if got := self.view.chosenKey; got != step.want {
			t.Fatalf("after %v chose %q, want %q", step.code, got, step.want)
		}
	}
	if !slices.Equal(self.opened, []string{"b", "c", "a", "c", "b"}) {
		t.Errorf("choosing the same item again reopened its pane: %v", self.opened)
	}
}

func TestEnterReadsThePaneAndEscapeReturnsToTheList(t *testing.T) {
	for _, enter := range []key.Key{{Code: key.Enter}, {Code: key.Right}, {Code: key.Rune, Value: '\t'}} {
		self := newFixture(t, "b", threeItems()...)
		if !self.view.Apply(enter) || !self.view.isReading {
			t.Fatalf("%+v did not move to the pane", enter)
		}
		self.press(key.Up)
		if got := self.panes["b"].applied; !slices.Equal(got, []key.Code{key.Up}) || self.view.chosenKey != "b" {
			t.Fatalf("up in the pane reached %v and chose %q", got, self.view.chosenKey)
		}
		if self.letter('q') {
			t.Fatal("the view claimed q, so the host could not close")
		}
		if !self.press(key.Escape) || self.view.isReading {
			t.Fatal("escape in the pane did not return to the list")
		}
		if self.press(key.Escape) {
			t.Fatal("escape in the list was claimed, so the host could not close")
		}
	}
	self := newFixture(t, "b", threeItems()...)
	self.press(key.Enter)
	if !self.press(key.Left) || self.view.isReading {
		t.Fatal("left did not return to the list")
	}
}

func TestPageKeysScrollThePaneFromTheList(t *testing.T) {
	self := newFixture(t, "b", threeItems()...)
	if !self.press(key.PageDown) || !self.press(key.PageUp) {
		t.Fatal("the pane did not take the page keys")
	}
	if got := self.panes["b"].applied; !slices.Equal(got, []key.Code{key.PageDown, key.PageUp}) || self.view.isReading {
		t.Fatalf("got %v, reading %t", got, self.view.isReading)
	}
}

func TestAnActionRunsOnTheChosenItemAndTheListCatchesUp(t *testing.T) {
	self := newFixture(t, "b", threeItems()...)
	if !self.letter('d') {
		t.Fatal("the action key was not used")
	}
	if !slices.Equal(self.acted, []string{"b"}) {
		t.Fatalf("acted on %v", self.acted)
	}
	if self.view.chosenKey != "c" || self.opened[len(self.opened)-1] != "c" {
		t.Fatalf("after removing b chose %q, opened %v", self.view.chosenKey, self.opened)
	}
	if self.letter('x') {
		t.Error("a letter with no action was claimed")
	}
	if self.view.Apply(key.Key{Code: key.Rune, Value: 'd', Mod: key.Ctrl}) {
		t.Error("ctrl+d ran the d action")
	}
}

func TestAnActionWaitsForTheListWhileThePaneIsRead(t *testing.T) {
	self := newFixture(t, "b", threeItems()...)
	self.press(key.Enter)
	for range 2 {
		if self.letter('d') {
			t.Fatal("the view claimed the action key while the pane was read")
		}
	}
	if len(self.acted) != 0 || self.view.chosenKey != "b" || !self.view.isReading {
		t.Fatalf("acted on %v, chose %q, reading %t", self.acted, self.view.chosenKey, self.view.isReading)
	}
	self.press(key.Escape)
	if !self.letter('d') || !slices.Equal(self.acted, []string{"b"}) {
		t.Fatalf("back in the list, d acted on %v", self.acted)
	}
}

func TestRefreshKeepsTheChoiceAndRefreshesThePane(t *testing.T) {
	self := newFixture(t, "b", threeItems()...)
	self.items = append([]Item{{Key: "z", Heading: running, Label: "zulu"}}, self.items...)
	self.view.Refresh(time.Unix(1, 0))
	if self.view.chosenKey != "b" || self.panes["b"].refreshes != 1 || len(self.opened) != 1 {
		t.Fatalf("chose %q, refreshed %d, opened %v", self.view.chosenKey, self.panes["b"].refreshes, self.opened)
	}
	self.press(key.Enter)
	self.items = slices.DeleteFunc(self.items, func(item Item) bool { return item.Key == "b" })
	self.view.Refresh(time.Unix(2, 0))
	if self.view.chosenKey != "c" || self.view.isReading {
		t.Fatalf("after b vanished chose %q, reading %t", self.view.chosenKey, self.view.isReading)
	}
	self.items = nil
	self.view.Refresh(time.Unix(3, 0))
	if self.view.Title() != "Things" || self.view.Status() != "" || self.press(key.Escape) {
		t.Fatal("an emptied list kept its pane or claimed escape")
	}
}

func TestAWideViewPutsTheListBesideThePane(t *testing.T) {
	const columns, lines = 90, 5
	self := newFixture(t, "b", threeItems()...)
	rows := plainRows(self.view.Draw(columns, lines))
	if len(rows) != lines {
		t.Fatalf("drew %d rows", len(rows))
	}
	paneColumns := columns - listColumns - dividerColumns
	if want := fmt.Sprintf(" │ b %dx%d", paneColumns, lines); !strings.Contains(rows[0], want) {
		t.Errorf("first row %q lacks %q", rows[0], want)
	}
	if !strings.HasPrefix(rows[0], running) || !strings.HasPrefix(rows[2], chosenMarker+"bravo") {
		t.Errorf("the list was drawn as %q", rows)
	}
	for _, row := range rows {
		list, _, isDivided := strings.Cut(row, " │ ")
		if !isDivided || width.Of(list) != listColumns || width.Of(row) > columns {
			t.Errorf("row %q puts the divider after %d cells, want %d", row, width.Of(list), listColumns)
		}
	}
}

func TestANarrowViewShowsOneSideAtATime(t *testing.T) {
	const columns, lines = 60, 8
	self := newFixture(t, "b", threeItems()...)
	list := strings.Join(plainRows(self.view.Draw(columns, lines)), "\n")
	if strings.Contains(list, "│") || !strings.Contains(list, chosenMarker+"bravo") {
		t.Fatalf("the narrow list was %q", list)
	}
	self.press(key.Enter)
	if got := plainRows(self.view.Draw(columns, lines))[0]; got != fmt.Sprintf("b %dx%d", columns, lines) {
		t.Fatalf("the narrow pane drew %q", got)
	}
}

func TestARowKeepsItsStatusRightAlignedAndElidesItsLabel(t *testing.T) {
	const columns = 20
	self := newFixture(t, "a", Item{Key: "a", Label: "a label much longer than the row", Status: "1m 30s"})
	row := plainRows(self.view.Draw(columns, 1))[0]
	if !strings.HasSuffix(row, "  1m 30s") || !strings.Contains(row, "…") || width.Of(row) > columns-1 {
		t.Fatalf("got %q", row)
	}
}

func TestAMarkLeadsTheLabelInItsOwnStyleAndStaysOutOfTheTitle(t *testing.T) {
	const columns = 20
	mark := style.Failure("✗")
	self := newFixture(t, "a", Item{Key: "a", Label: "a label much longer than the row", Mark: mark, Status: "1m 30s"})
	row := self.view.Draw(columns, 1)[0]
	if !strings.Contains(row, mark) {
		t.Errorf("got %q, want the mark in its own style", row)
	}
	plain := style.Plain(row)
	if !strings.HasPrefix(plain, "› ✗ a lab") || !strings.Contains(plain, "…  1m 30s") || width.Of(plain) > columns-1 {
		t.Errorf("got %q, want the mark, the elided label, then the status", plain)
	}
	if got := self.view.Title(); got != "Things"+titleSeparator+"a label much longer than the row" {
		t.Errorf("got title %q, want it without the mark", got)
	}
}

func TestLabelsLineUpWhetherOrNotTheirRowHasAMark(t *testing.T) {
	self := newFixture(t, "a",
		Item{Key: "a", Heading: "Running", Label: "build"},
		Item{Key: "b", Heading: finished, Label: "check", Mark: style.Failure("✗")},
		Item{Key: "c", Heading: finished, Label: "docs", Mark: style.Success("✓")},
	)
	rows := listText(self.view.Draw(60, 6))
	want := []string{"Running", "›   build", "", finished, "  ✗ check", "  ✓ docs"}
	if !slices.Equal(rows, want) {
		t.Errorf("got %q, want %q", rows, want)
	}
}

func TestTheListScrollsToKeepTheChoiceInView(t *testing.T) {
	const lines = 4
	var items []Item
	for index := range 12 {
		items = append(items, Item{Key: strconv.Itoa(index), Heading: finished, Label: fmt.Sprintf("item %02d", index)})
	}
	self := newFixture(t, "0", items...)
	first := listText(self.view.Draw(60, lines))
	if first[0] != finished {
		t.Fatalf("the first item did not bring its heading: %q", first)
	}
	self.press(key.End)
	last := listText(self.view.Draw(60, lines))
	if last[len(last)-1] != chosenMarker+"item 11" {
		t.Fatalf("the last item is out of view: %q", last)
	}
	self.press(key.Home)
	if got := listText(self.view.Draw(60, lines)); got[0] != finished {
		t.Fatalf("returning to the first item left the heading out: %q", got)
	}
}

func TestAnOverflowingListDrawsAScrollbarThatFollowsTheChoice(t *testing.T) {
	const lines = 4
	var items []Item
	for index := range 12 {
		items = append(items, Item{Key: strconv.Itoa(index), Label: fmt.Sprintf("item %02d", index), Status: "1s"})
	}
	self := newFixture(t, "0", items...)
	for _, columns := range []int{60, 120} {
		self.press(key.Home)
		if got := thumbRows(self.view.Draw(columns, lines)); !slices.Equal(got, []int{0}) {
			t.Fatalf("at %d columns, the thumb stood on rows %v at the top", columns, got)
		}
		self.press(key.End)
		rows := self.view.Draw(columns, lines)
		if got := thumbRows(rows); !slices.Equal(got, []int{lines - 1}) {
			t.Fatalf("at %d columns, the thumb stood on rows %v at the bottom", columns, got)
		}
		if row := style.Plain(rows[0]); !strings.Contains(row, "1s ░") || width.Of(strings.Split(row, "│")[0]) > columns {
			t.Fatalf("at %d columns, the bar did not follow the status: %q", columns, row)
		}
	}
	short := newFixture(t, "0", threeItems()...)
	for _, row := range plainRows(short.view.Draw(60, 6)) {
		if strings.ContainsAny(row, "█░") {
			t.Fatalf("a list that fits drew a scrollbar: %q", row)
		}
	}
}

func listText(rows []string) []string {
	text := plainRows(rows)
	for index, row := range text {
		text[index] = strings.TrimRight(strings.TrimRight(row, "█░"), " ")
	}
	return text
}

func thumbRows(rows []string) []int {
	var thumb []int
	for index, row := range rows {
		if strings.Contains(style.Plain(row), "█") {
			thumb = append(thumb, index)
		}
	}
	return thumb
}

func TestAnEmptyViewSaysSoAndStillRunsItsActions(t *testing.T) {
	self := newFixture(t, "")
	if got := style.Plain(self.view.Draw(40, 3)[0]); got != "Nothing here." {
		t.Fatalf("drew %q", got)
	}
	if self.view.Title() != "Things" {
		t.Fatal("the empty view titled itself wrongly")
	}
	if self.press(key.Escape) {
		t.Fatal("an empty view claimed escape")
	}
	self.letter('d')
	if len(self.acted) != 1 {
		t.Fatal("an empty view did not run its action")
	}
}
