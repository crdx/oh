package picker

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

func TestARunningSessionIsColouredWithoutAMarker(t *testing.T) {
	self := &sessionList{store: Store{Sessions: []*Session{{IsRunning: true, MessageCount: 40}, {}}}}
	got := self.RenderRow(0, false, 80)
	want := style.RunningSession(row(self.at(0), false, 80))

	if got != want {
		t.Errorf("expected a running row, got %q", got)
	}
}

func TestEveryConversationIsDrawnAlikeWhateverItHolds(t *testing.T) {
	self := &sessionList{store: Store{Sessions: []*Session{
		{Name: "able-dolphin", MessageCount: 1},
		{Name: "tame-impala", MessageCount: 40},
		{Name: "chewy-sardine", MessageCount: 1, IsRunning: true},
	}}}

	if got, want := self.RenderRow(0, false, 80), style.Answer(row(self.at(0), false, 80)); got != want {
		t.Errorf("expected a short conversation to be drawn plainly, got %q", got)
	}
	if got, want := self.RenderRow(1, false, 80), style.Answer(row(self.at(1), false, 80)); got != want {
		t.Errorf("expected a longer conversation to be drawn plainly, got %q", got)
	}
	if got, want := self.RenderRow(0, true, 80), style.Answer(row(self.at(0), true, 80)); got != want {
		t.Errorf("expected the chosen row to leave its selection colour to the menu, got %q", got)
	}
	if got, want := self.RenderRow(2, false, 80), style.RunningSession(row(self.at(2), false, 80)); got != want {
		t.Errorf("expected a running session to stay running whatever it holds, got %q", got)
	}
	if got, want := self.RenderRow(2, true, 80), style.RunningSession(row(self.at(2), true, 80)); got != want {
		t.Errorf("expected a running row to keep its semantic style before the menu applies selection, got %q", got)
	}
}

func TestAChosenSessionFromAnotherWorkspaceLeavesSelectionColourToTheMenu(t *testing.T) {
	storedSession := &Session{Name: "wiry-turtle", IsOtherWorkspace: true}
	self := &sessionList{
		store:               Store{Sessions: []*Session{storedSession}},
		isAllWorkspacesView: true,
	}

	got := self.RenderRow(0, true, 120)
	want := style.OtherWorkspaceSession.Over(renderRowInView(storedSession, true, 120, true))
	if got != want {
		t.Errorf("expected the workspace style before the menu applies selection, got %q", got)
	}
}

func deleteKeypress() key.Key {
	return key.Key{Code: key.Delete}
}

func openKeypress() key.Key {
	return key.Key{Code: key.Enter}
}

func TestASessionAnimalIncludesItsNameAndEmoji(t *testing.T) {
	got := formatSessionAnimal(&Session{Name: "chewy-sardine"})
	if got != "🐟 chewy-sardine" {
		t.Errorf("unexpected session animal: %q", got)
	}
}

func TestAnUntitledSessionDoesNotPutAnEscapeSequenceThroughTheClipper(t *testing.T) {
	got := formatSessionTitle(&Session{})

	if strings.ContainsRune(got, '\x1b') {
		t.Errorf("expected an unpainted title, got %q", got)
	}

	if style.MeasureWidth(got) != width.Of(tr.UntitledSession) {
		t.Errorf("expected the placeholder title, got %q", got)
	}
}

func TestASessionPickerWithNothingToDeleteWithRemovesNothing(t *testing.T) {
	self := &sessionList{store: Store{Sessions: []*Session{{Name: "thick-poodle"}}}}

	if _, isBound := self.BuildRemoval(0, deleteKeypress()); isBound {
		t.Error("expected no session to be deletable without a deleter")
	}
}

func TestTheFirstPopulatedViewOpensWhenThisWorkspaceHasNoSessions(t *testing.T) {
	self := &sessionList{store: Store{Sessions: []*Session{{
		Name:             "wiry-turtle",
		IsOtherWorkspace: true,
	}}}}

	self.openFirstPopulatedView()
	if !self.isAllWorkspacesView || self.Len() != 1 {
		t.Errorf("expected every workspace, got all=%t rows=%d", self.isAllWorkspacesView, self.Len())
	}
}

func TestThisWorkspaceOpensWhenItHasSessions(t *testing.T) {
	self := &sessionList{store: Store{Sessions: []*Session{
		{Name: "thick-poodle"},
		{Name: "wiry-turtle", IsOtherWorkspace: true},
	}}}

	self.openFirstPopulatedView()
	if self.isAllWorkspacesView || self.Len() != 1 {
		t.Errorf("expected this workspace, got all=%t rows=%d", self.isAllWorkspacesView, self.Len())
	}
}

func TestTabSwitchesBetweenThisWorkspaceAndAllWorkspaces(t *testing.T) {
	self := &sessionList{store: Store{Sessions: []*Session{
		{Name: "thick-poodle"},
		{Name: "wiry-turtle", WorkspaceDir: "/home/alice/another", IsOtherWorkspace: true},
	}}}

	if self.Len() != 1 || self.at(0).Name != "thick-poodle" {
		t.Fatalf("expected only this workspace first, got %+v", self.listRows())
	}
	if !self.SwitchScope() {
		t.Fatal("expected the scope to switch")
	}
	if self.Len() != 2 || !strings.Contains(self.RenderColumnHeader(120), "Workspace") {
		t.Fatalf("expected every workspace and its column, got %+v", self.listRows())
	}
	if self.IsChoosable(1) {
		t.Error("expected another workspace's session not to be openable")
	}

	self.SwitchScope()
	if self.Len() != 1 {
		t.Errorf("expected this workspace again, got %d rows", self.Len())
	}
}

func TestAnotherWorkspacesSessionIsReadButNeverOpened(t *testing.T) {
	self := &sessionList{
		store: Store{
			Sessions: []*Session{{
				Name:             "wiry-turtle",
				WorkspaceDir:     "/home/alice/another",
				IsOtherWorkspace: true,
			}},
			Delete: func(*Session) error { return nil },
			Read:   func(*Session, int) ([]string, error) { return []string{"a line"}, nil },
		},
		isAllWorkspacesView: true,
	}

	if !self.IsReachable(0) {
		t.Fatal("expected another workspace's session to be reachable for reading")
	}
	if self.IsChoosable(0) {
		t.Error("expected another workspace's session not to be openable")
	}
	if _, err := self.choose(0); err == nil {
		t.Error("expected another workspace's session to refuse direct opening")
	}
	preview, isBound := self.BuildPreview(0, key.Key{Code: key.Enter})
	if !isBound || preview.UnavailableLabel != tr.OtherWorkspaceLabel ||
		preview.UnavailableMessage != fmt.Sprintf(tr.OtherWorkspaceMessage, "/home/alice/another") {
		t.Errorf("unexpected preview: %+v, bound %t", preview, isBound)
	}
}

func TestAnotherWorkspacesSessionIsDeleted(t *testing.T) {
	var deleted []string
	self := &sessionList{
		store: Store{
			Sessions: []*Session{{Name: "wiry-turtle", IsOtherWorkspace: true}},
			Delete: func(storedSession *Session) error {
				deleted = append(deleted, storedSession.Name)
				return nil
			},
		},
		isAllWorkspacesView: true,
	}

	removal, isBound := self.BuildRemoval(0, deleteKeypress())
	if wantPrompt := fmt.Sprintf(tr.DeletePrompt, deletePromptKeyName, "wiry-turtle"); !isBound || removal.Prompt != wantPrompt {
		t.Fatalf("got %q and %t, want %q", removal.Prompt, isBound, wantPrompt)
	}
	if err := removal.Perform(); err != nil {
		t.Fatal(err)
	}
	removal.Apply()

	if !slices.Equal(deleted, []string{"wiry-turtle"}) {
		t.Errorf("got the sessions deleted as %v", deleted)
	}
	if self.Len() != 0 {
		t.Errorf("expected the session to be gone, got %d rows", self.Len())
	}
}

func TestDeletingTakesTheSessionOutOfTheList(t *testing.T) {
	var deleted []string
	self := &sessionList{store: Store{
		Sessions: []*Session{{Name: "thick-poodle"}, {Name: "funny-badger"}},
		Delete: func(storedSession *Session) error {
			deleted = append(deleted, storedSession.Name)
			return nil
		},
	}}

	removal, isBound := self.BuildRemoval(0, deleteKeypress())
	if !isBound {
		t.Fatal("expected a stored session to be deletable")
	}
	if removal.Prompt != fmt.Sprintf(tr.DeletePrompt, deletePromptKeyName, "thick-poodle") {
		t.Errorf("unexpected prompt: %q", removal.Prompt)
	}
	if err := removal.Perform(); err != nil {
		t.Fatal(err)
	}
	removal.Apply()

	if self.Len() != 1 || self.at(0).Name != "funny-badger" {
		t.Errorf("expected the session to be gone, got %d rows", self.Len())
	}
	if !slices.Equal(deleted, []string{"thick-poodle"}) {
		t.Errorf("got the sessions deleted as %v", deleted)
	}
}

func TestARunningSessionIsNotDeleted(t *testing.T) {
	self := &sessionList{store: Store{
		Sessions: []*Session{{Name: "chewy-sardine", IsRunning: true}},
		Delete:   func(*Session) error { return nil },
	}}

	if _, isBound := self.BuildRemoval(0, deleteKeypress()); isBound {
		t.Error("expected a running session not to be offered for deletion")
	}
}

func TestAnUnboundKeyAsksForNothing(t *testing.T) {
	self := &sessionList{store: Store{
		Sessions: []*Session{{Name: "thick-poodle"}},
		Delete:   func(*Session) error { return nil },
	}}

	for _, letter := range []rune{'a', 'x'} {
		if _, isBound := self.BuildRemoval(0, key.Key{Code: key.Rune, Value: letter}); isBound {
			t.Errorf("expected the unbound letter %q to be left alone", letter)
		}
	}
	if _, isBound := self.BuildRemoval(0, key.Key{Code: key.Enter}); isBound {
		t.Error("expected enter to be left alone")
	}
}

func TestARunningSessionIsReadButNeverOpened(t *testing.T) {
	self := &sessionList{store: Store{
		Sessions: []*Session{{Name: "chewy-sardine", IsRunning: true}, {Name: "thick-poodle"}},
		Read:     func(*Session, int) ([]string, error) { return []string{"a line"}, nil },
	}}

	if self.IsChoosable(0) {
		t.Error("expected a running session to stay closed to opening")
	}
	if !self.IsReachable(0) {
		t.Error("expected a running session to be reachable so it can be read")
	}
	if _, isBound := self.BuildPreview(0, key.Key{Code: key.Enter}); !isBound {
		t.Error("expected a running session to be readable")
	}
}

func TestASessionCannotBeReadWithoutSomethingToReadItWith(t *testing.T) {
	self := &sessionList{store: Store{Sessions: []*Session{{Name: "chewy-sardine", IsRunning: true}}}}

	if self.IsReachable(0) {
		t.Error("expected a running session to be left alone when nothing can read it")
	}
	if _, isBound := self.BuildPreview(0, key.Key{Code: key.Enter}); isBound {
		t.Error("expected no preview when nothing can read it")
	}
}

func TestASessionWhoseSizeIsUnknownIsDrawnWithADash(t *testing.T) {
	if got := FormatSize(0); got != unknownSize {
		t.Errorf("got %q", got)
	}
}

func TestOnlyASizeThatIsDrawnIsMeasured(t *testing.T) {
	measured := 0
	first := &Session{Name: "thick-poodle"}
	second := &Session{Name: "tame-impala"}
	self := &sessionList{store: Store{
		Sessions: []*Session{first, second},
		Measure: func(*Session) int64 {
			measured++
			return 2 << 20
		},
	}}

	self.RenderRow(0, false, roomForSize-1)
	self.RenderRow(0, false, roomForSize)
	self.RenderRow(0, false, roomForSize)

	if measured != 1 {
		t.Errorf("measured %d sessions, want only the one drawn with its size", measured)
	}
	if first.Bytes != 2<<20 {
		t.Errorf("first session has %d bytes after measurement", first.Bytes)
	}
	if second.Bytes != 0 {
		t.Errorf("second session was measured before it was drawn: %d bytes", second.Bytes)
	}
}

func TestAnUnavailableSizeIsMeasuredOnlyOnce(t *testing.T) {
	measured := 0
	self := &sessionList{store: Store{
		Sessions: []*Session{{Name: "thick-poodle"}},
		Measure: func(*Session) int64 {
			measured++
			return 0
		},
	}}

	self.RenderRow(0, false, roomForSize)
	self.RenderRow(0, false, roomForSize)

	if measured != 1 {
		t.Errorf("attempted the measurement %d times", measured)
	}
}

func TestWorkspaceRowsAreReusedUntilTheListingChanges(t *testing.T) {
	first := &Session{Name: "first"}
	other := &Session{Name: "other", IsOtherWorkspace: true}
	second := &Session{Name: "second"}
	self := &sessionList{store: Store{Sessions: []*Session{first, other, second}}}

	initial := self.listRows()
	if len(initial) != 2 || initial[0] != first || initial[1] != second {
		t.Fatalf("wrong workspace sessions: %v", initial)
	}
	if &self.listRows()[0] != &initial[0] {
		t.Fatal("the unchanged workspace was filtered again")
	}

	self.forget(0)
	if rows := self.listRows(); len(rows) != 1 || rows[0] != second {
		t.Fatalf("deleting a session kept the old workspace rows: %v", rows)
	}
	self.SwitchScope()
	if rows := self.listRows(); len(rows) != 2 || rows[0] != other {
		t.Fatalf("switching scope hid a session: %v", rows)
	}
}
