package menu

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/internal/app/ansi"
	"crdx.org/oh/internal/app/key"
	"crdx.org/oh/internal/app/link"
	"crdx.org/oh/internal/util/strutil"
)

var updateGoldens = flag.Bool("update", false, "write what was drawn back to the golden files")

func paintedRows() *fakeList {
	return &fakeList{
		rows: []string{
			"chewy-sardine   why does the spinner stutter when a tool runs",
			"thick-poodle    add support for reasoning traces",
			"funny-badger    the cancelled turn leaves a tool call unanswered",
			"able-dolphin    (untitled)",
			"tame-impala     rename the harness to oh",
		},
		unrunnable: []bool{true, false, false, false, false},
	}
}

func inline(work func()) { work() }

func compareWithGolden(t *testing.T, name string, drawn string) {
	t.Helper()

	goldenPath := filepath.Join("testdata", name)

	if *updateGoldens {
		if err := os.MkdirAll(filepath.Dir(goldenPath), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(goldenPath, []byte(drawn), 0o600); err != nil {
			t.Fatal(err)
		}

		return
	}

	want, err := os.ReadFile(goldenPath) //nolint:gosec // fixed testdata path
	if err != nil {
		t.Fatal(err)
	}

	if drawn != string(want) {
		t.Errorf("menu differs from %s\n--- got ---\n%s--- want ---\n%s", goldenPath, drawn, want)
	}
}

func TestGoldenWhatAMenuPaintsMatchesTheGolden(t *testing.T) {
	frames := []struct {
		name   string
		room   int
		height int
		cursor int
		query  string
	}{
		{name: "the cursor resting on the first row that can be chosen", room: 80, height: 24, cursor: 1},
		{name: "the cursor further down the list", room: 80, height: 24, cursor: 3},
		{name: "no room for every row, so the list is scrolled to the cursor", room: 80, height: 6, cursor: 4},
		{name: "a narrow terminal, with the columns clipped", room: 46, height: 24, cursor: 1},
		{name: "one row of room, which is as small as the list goes", room: 80, height: 1, cursor: 2},
		{name: "a filter narrowing the list to what was typed", room: 80, height: 24, cursor: 1, query: "the"},
		{name: "a filter nothing answers to", room: 80, height: 24, cursor: -1, query: "nothing at all"},
	}

	var output strings.Builder

	for _, frame := range frames {
		fmt.Fprintf(&output, "=== %s ===\n%s\n", frame.name, strutil.VisibleEscapes(
			Paint(paintedRows(), frame.room, frame.height, frame.cursor, frame.query),
		))
	}

	compareWithGolden(t, "painted.ansi", output.String())
}

func TestGoldenTheCompleteMenuLifecycleMatchesTheGolden(t *testing.T) {
	keys := make(chan key.Key, 4)
	keys <- key.Key{Code: key.Down}
	keys <- key.Key{Code: key.Rune, Value: '/'}
	keys <- key.Key{Code: key.Rune, Value: 'f'}
	keys <- key.Key{Code: key.Enter}
	close(keys)

	var output strings.Builder
	chosen, err := chooseTo(
		paintedRows(),
		keys,
		func() (int, int) { return 46, 6 },
		&output,
		inline,
	)
	if err != nil {
		t.Fatal(err)
	}
	if chosen != 2 {
		t.Errorf("chose row %d, want 2", chosen)
	}

	compareWithGolden(t, "lifecycle.ansi", strutil.VisibleEscapes(output.String()))
}

func TestGoldenAMenuOpeningPastRowsThatCannotBeChosenMatchesTheGolden(t *testing.T) {
	rows := reachableRows(
		"chewy-sardine   why does the spinner stutter when a tool runs",
		"thick-poodle    add support for reasoning traces",
		"funny-badger    the cancelled turn leaves a tool call unanswered",
	)
	rows.unrunnable = []bool{true, true, false}

	keys := make(chan key.Key, 2)
	keys <- key.Key{Code: key.Enter}
	keys <- key.Key{Code: key.Enter}
	close(keys)

	var output strings.Builder
	chosen, err := chooseTo(rows, keys, func() (int, int) { return 46, 9 }, &output, inline)
	if err != nil {
		t.Fatal(err)
	}
	if chosen != 2 {
		t.Errorf("chose row %d, want 2", chosen)
	}

	compareWithGolden(t, "reached.ansi", strutil.VisibleEscapes(output.String()))
}

func TestGoldenTheCompleteRemovalLifecycleMatchesTheGolden(t *testing.T) {
	rows := &removableList{
		fakeList: fakeList{
			rows: []string{
				"chewy-sardine   why does the spinner stutter when a tool runs",
				"thick-poodle    add support for reasoning traces",
				"funny-badger    the cancelled turn leaves a tool call unanswered",
				"able-dolphin    (untitled)",
			},
			unrunnable: []bool{true, false, false, false},
		},
		refused: []string{"able-dolphin    (untitled)"},
	}

	keypresses := []key.Key{
		archiveKey(),
		{Code: key.Rune, Value: 'n'},
		archiveKey(),
		archiveKey(),
		{Code: key.End},
		archiveKey(),
		archiveKey(),
		{Code: key.Up},
		{Code: key.Enter},
	}

	keys := make(chan key.Key, len(keypresses))
	for _, keypress := range keypresses {
		keys <- keypress
	}
	close(keys)

	var output strings.Builder
	chosen, err := chooseTo(rows, keys, func() (int, int) { return 46, 6 }, &output, inline)
	if err != nil {
		t.Fatal(err)
	}
	if chosen != 1 {
		t.Errorf("chose row %d, want 1", chosen)
	}
	if !slices.Equal(rows.removed, []string{"thick-poodle    add support for reasoning traces"}) {
		t.Errorf("got the rows removed as %v", rows.removed)
	}

	compareWithGolden(t, "removal.ansi", strutil.VisibleEscapes(output.String()))
}

func TestGoldenTheCompleteSwitchingLifecycleMatchesTheGolden(t *testing.T) {
	rows := &switchableList{
		removableList: removableList{
			fakeList: fakeList{
				rows: []string{
					"thick-poodle    add support for reasoning traces",
					"funny-badger    the cancelled turn leaves a tool call unanswered",
				},
			},
		},
		other: []string{"tame-impala     rename the harness to oh"},
	}

	keypresses := []key.Key{
		{Code: key.Right},
		archiveKey(),
		archiveKey(),
		{Code: key.Left},
		{Code: key.Enter},
	}

	keys := make(chan key.Key, len(keypresses))
	for _, keypress := range keypresses {
		keys <- keypress
	}
	close(keys)

	var output strings.Builder
	chosen, err := chooseTo(rows, keys, func() (int, int) { return 46, 6 }, &output, inline)
	if err != nil {
		t.Fatal(err)
	}
	if chosen != 0 {
		t.Errorf("chose row %d, want 0", chosen)
	}
	if !slices.Equal(rows.removed, []string{"tame-impala     rename the harness to oh"}) {
		t.Errorf("got the rows removed as %v", rows.removed)
	}

	compareWithGolden(t, "switching.ansi", strutil.VisibleEscapes(output.String()))
}

func TestGoldenTheCompletePreviewLifecycleMatchesTheGolden(t *testing.T) {
	rows := &previewableList{
		fakeList: fakeList{
			rows: []string{
				"chewy-sardine   why does the spinner stutter when a tool runs",
				"thick-poodle    add support for reasoning traces",
				"quiet-marmot    tidy the changelog",
			},
			unrunnable: []bool{true, false, false},
		},
		read: map[string][]string{
			"thick-poodle    add support for reasoning traces": {
				"› have a look at that",
				"",
				"I'll have a look at how the editor draws its prompt.",
				"",
				"grep prompt *.go ✓ 1L",
				"",
				"The prompt is drawn by layout, which wraps the buffer against",
				link.RenderURL("the terminal width and reports where the cursor landed.", "file:///workspace/layout.go"),
			},
			"quiet-marmot    tidy the changelog": {
				"› tidy the changelog",
				"",
				"The changelog is tidy.",
			},
		},
	}

	keypresses := []key.Key{
		{Code: key.Enter},
		{Code: key.Right},
		{Code: key.Right},
		{Code: key.Left},
		{Code: key.Up},
		{Code: key.Up},
		{Code: key.PageDown},
		{Code: key.Home},
		{Code: key.Rune, Value: 'q'},
		{Code: key.Enter},
		{Code: key.Enter},
	}

	keys := make(chan key.Key, len(keypresses))
	for _, keypress := range keypresses {
		keys <- keypress
	}
	close(keys)

	var output strings.Builder
	chosen, err := chooseTo(rows, keys, func() (int, int) { return 46, 9 }, &output, inline)
	if err != nil {
		t.Fatal(err)
	}
	if chosen != 1 {
		t.Errorf("chose row %d, want 1", chosen)
	}

	compareWithGolden(t, "previewed.ansi", strutil.VisibleEscapes(output.String()))
}

func TestGoldenRemovingFromAPreviewMatchesTheGolden(t *testing.T) {
	rows := removablePreviewableRows(
		"chewy-sardine   why does the spinner stutter when a tool runs",
		"thick-poodle    add support for reasoning traces",
		"quiet-marmot    tidy the changelog",
	)
	rows.refused = []string{"quiet-marmot    tidy the changelog"}

	keypresses := []key.Key{
		{Code: key.Down},
		{Code: key.Enter},
		archiveKey(),
		{Code: key.Up},
		archiveKey(),
		archiveKey(),
		{Code: key.Enter},
		archiveKey(),
		archiveKey(),
		{Code: key.Up},
		{Code: key.Escape},
		{Code: key.Up},
		{Code: key.Enter},
		{Code: key.Enter},
	}

	keys := make(chan key.Key, len(keypresses))
	for _, keypress := range keypresses {
		keys <- keypress
	}
	close(keys)

	var output strings.Builder
	chosen, err := chooseTo(rows, keys, func() (int, int) { return 46, 9 }, &output, inline)
	if err != nil {
		t.Fatal(err)
	}
	if chosen != 0 {
		t.Errorf("chose row %d, want 0", chosen)
	}
	if !slices.Equal(rows.removed, []string{"thick-poodle    add support for reasoning traces"}) {
		t.Errorf("got the rows removed as %v", rows.removed)
	}

	compareWithGolden(t, "previewremoval.ansi", strutil.VisibleEscapes(output.String()))
}

type capturedMenuFrames chan string

func (self capturedMenuFrames) Write(data []byte) (int, error) {
	self <- string(data)
	return len(data), nil
}

func TestGoldenResizeBatchDrawsThePickerBeforeAndAfterTheBurst(t *testing.T) {
	var drawn string
	synctest.Test(t, func(t *testing.T) {
		room := 46
		list := listState(paintedRows(), 1)
		list.measure = func() (int, int) { return room, 6 }
		frames := make(capturedMenuFrames)
		list.screen = frames
		keys := make(chan key.Key, 1)
		list.keys = keys
		resizes := make(chan os.Signal, 1)

		finished := make(chan struct{})
		go func() {
			defer close(finished)
			if _, err := list.pick(resizes); !errors.Is(err, ErrCancelled) {
				t.Errorf("picker finished with %v, want cancellation", err)
			}
		}()

		initial := <-frames
		room = 36
		resizes <- syscall.SIGWINCH
		first := <-frames
		room = 20
		time.Sleep(30 * time.Millisecond)
		resizes <- syscall.SIGWINCH
		synctest.Wait()
		time.Sleep(99 * time.Millisecond)
		select {
		case <-frames:
			t.Error("picker drew a follow-up resize before the burst settled")
		default:
		}
		last := <-frames
		keys <- key.Key{Code: key.Escape}
		<-finished

		drawn = fmt.Sprintf("=== initial at 46 columns ===\n%s\n=== first resize at 36 columns ===\n%s\n=== final resize at 20 columns ===\n%s", strutil.VisibleEscapes(initial), strutil.VisibleEscapes(first), strutil.VisibleEscapes(last))
	})
	compareWithGolden(t, "resized.ansi", drawn)
}

type presentationWrites []string

func (self *presentationWrites) Write(message []byte) (int, error) {
	*self = append(*self, string(message))
	return len(message), nil
}

func TestThePickerSwitchesScreensOnlyWithACompleteFrame(t *testing.T) {
	for _, shouldChoose := range []bool{false, true} {
		keys := make(chan key.Key, 2)
		keys <- key.Key{Code: key.Down}
		if shouldChoose {
			keys <- key.Key{Code: key.Enter}
		} else {
			keys <- key.Key{Code: key.Escape}
		}
		var writes presentationWrites
		alternateScreen := NewAlternateScreen(&writes)
		_, err := choose(paintedRows(), keys, func() (int, int) { return 46, 6 }, inline, alternateScreen)
		wantWrites := 2
		if !shouldChoose {
			alternateScreen.Close()
			if !errors.Is(err, ErrCancelled) {
				t.Fatalf("cancelling returned %v", err)
			}
			wantWrites++
		} else if err != nil {
			t.Fatal(err)
		}
		if len(writes) != wantWrites {
			t.Fatalf("got %d writes, want %d: %q", len(writes), wantWrites, writes)
		}
		if !strings.HasPrefix(writes[0], ansi.BeginFrame+ansi.EnterAltScreen) ||
			!strings.Contains(writes[0], "chewy-sardine") || !strings.HasSuffix(writes[0], ansi.EndFrame) {
			t.Fatalf("the alternate screen opened before the first frame: %q", writes[0])
		}
		if !strings.HasPrefix(writes[1], ansi.BeginFrame) || strings.Contains(writes[1], ansi.EnterAltScreen) {
			t.Errorf("the picker did not repaint inside its own buffer: %q", writes[1])
		}
		if !shouldChoose && writes[2] != ansi.Frame(key.Disable+ansi.LeaveAltScreen+ansi.ShowCursor) {
			t.Errorf("cancelling left the terminal in the picker: %q", writes[2])
		}
	}
}

func chooseTo(rows List, keys <-chan key.Key, measure func() (int, int), output io.Writer, startWork func(func())) (int, error) {
	alternateScreen := NewAlternateScreen(output)
	defer alternateScreen.Close()
	return choose(rows, keys, measure, startWork, alternateScreen)
}

func TestReopeningAnAlternateScreenKeepsItsOutput(t *testing.T) {
	var writes presentationWrites
	alternateScreen := NewAlternateScreen(&writes)
	alternateScreen.draw("first menu")
	alternateScreen.Close()
	alternateScreen.draw("second menu")
	alternateScreen.Close()

	leave := ansi.Frame(key.Disable + ansi.LeaveAltScreen + ansi.ShowCursor)
	want := []string{ansi.Frame(enterScreen + "first menu"), leave, ansi.Frame(enterScreen + "second menu"), leave}
	if !slices.Equal(writes, want) {
		t.Fatalf("got terminal writes %q, want %q", writes, want)
	}
}
