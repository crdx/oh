package modal

import (
	"errors"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/overlay"
	"crdx.org/oh/pkg/ui/style"
)

func TestLiveDialogRecoversAfterALoadFailure(t *testing.T) {
	failure := errors.New("cannot read the listing")
	var dialog *Dialog
	open := func() error {
		return showLiveInto(&dialog, func() (Content, error) {
			return Content{Title: "Example", Body: Text("the listing")}, failure
		})
	}
	if err := open(); !errors.Is(err, failure) || dialog != nil {
		t.Fatal("an initial failure should stay outside the modal")
	}
	failure = nil
	if err := open(); err != nil {
		t.Fatal(err)
	}
	at := time.Unix(100, 0)
	dialog.Refresh(at)
	dialog.Frame(50, 6)
	failure = errors.New("no longer present")
	dialog.Refresh(time.Time{})
	if !strings.Contains(dialog.Frame(50, 6), style.Error(failure)) {
		t.Fatal("the old listing hid the failure")
	}
	failure = nil
	dialog.Refresh(time.Time{})
	if !strings.Contains(dialog.Frame(50, 6), "the listing") {
		t.Fatal("the next load did not replace the error")
	}
}

func TestChangingRowsUseAnUnambiguousAnchor(t *testing.T) {
	rows := []string{"old", "repeated", "repeated", "keep", "last", "more"}
	dialog := Live(func() (Content, error) {
		current := rows
		return Content{Body: func(int) []string { return current }}, nil
	})
	dialog.Frame(30, 5)
	dialog.Apply(key.Key{Code: key.Down})
	rows = []string{"new", "before", "repeated", "repeated", "keep", "last", "more"}
	dialog.Refresh(time.Time{})
	dialog.Frame(30, 5)
	if dialog.offset != 2 {
		t.Fatalf("repeated lines moved the page to %d", dialog.offset)
	}
	rows = []string{"a", "b", "c", "d", "e", "f"}
	dialog.Refresh(time.Time{})
	dialog.Frame(30, 5)
	if dialog.offset != 2 {
		t.Fatal("without an anchor the page should keep its offset")
	}
}

func TestStartAtBottomFollowsUntilTheReaderScrollsAway(t *testing.T) {
	text := "one\ntwo\nthree\nfour\nfive\nsix\nseven"
	var dialog *Dialog
	if err := showLiveInto(&dialog, func() (Content, error) {
		return Content{Body: Text(text), StartAtBottom: true}, nil
	}); err != nil {
		t.Fatal(err)
	}
	check := func(columns int, lines int, first string, last string) {
		t.Helper()
		dialog.Frame(columns, lines)
		page := dialog.rows[dialog.offset : dialog.offset+dialog.height]
		if page[0] != first || page[len(page)-1] != last {
			t.Fatalf("got %q, want %q through %q", page, first, last)
		}
	}
	dialog.Refresh(time.Unix(100, 0))
	check(30, 6, "four", "seven")
	check(24, 5, "five", "seven")
	text += "\neight"
	dialog.Refresh(time.Time{})
	check(24, 5, "six", "eight")
	dialog.Apply(key.Key{Code: key.Up})
	text += "\nnine"
	dialog.Refresh(time.Time{})
	check(24, 5, "five", "seven")
	check(32, 6, "five", "eight")
	dialog.Apply(key.Key{Code: key.End})
	text += "\nten"
	dialog.Refresh(time.Time{})
	check(32, 6, "seven", "ten")
	dialog.Apply(key.Key{Code: key.Home})
	check(32, 6, "one", "four")
}

func TestRefreshFailurePreservesBothReadingAndFollowing(t *testing.T) {
	for _, isFollowing := range []bool{false, true} {
		var dialog *Dialog
		var failure error
		text := "one\ntwo\nthree\nfour\nfive\nsix\nseven"
		err := showLiveInto(&dialog, func() (Content, error) {
			return Content{Body: Text(text), StartAtBottom: true}, failure
		})
		if err != nil {
			t.Fatal(err)
		}
		dialog.Refresh(time.Unix(1, 0))
		dialog.Frame(40, 6)
		if !isFollowing {
			dialog.Apply(key.Key{Code: key.Up})
		}
		before := dialog.Frame(40, 6)
		failure = errors.New("try again")
		for range 2 {
			dialog.Refresh(time.Time{})
			if !strings.Contains(dialog.Frame(40, 6), style.Error(failure)) {
				t.Fatal("the failure was hidden")
			}
			dialog.Apply(key.Key{Code: key.Home})
		}
		failure = nil
		text += "\neight"
		dialog.Refresh(time.Time{})
		after := dialog.Frame(40, 6)
		if isFollowing && !strings.Contains(after, "eight") || !isFollowing && after != before {
			t.Errorf("following %t: recovery changed the reading position: %q", isFollowing, after)
		}
	}
}

func TestOutputPagesKeepEachStatusWithItsOwnText(t *testing.T) {
	var dialog *Dialog
	var failure error
	content := Content{Title: "Task", Status: "run 1", Body: Text("one\ntwo\nthree\nfour\nfive"), StartAtBottom: true}
	if err := showLiveInto(&dialog, func() (Content, error) {
		return content, failure
	}); err != nil {
		t.Fatal(err)
	}
	check := func(status string, body string) {
		t.Helper()
		dialog.Refresh(time.Time{})
		frame := strings.Split(style.Plain(dialog.Frame(50, 5)), "\r\n")
		last := len(frame) - 1
		if !strings.HasSuffix(frame[last], " "+status+" ──╯") || strings.Contains(strings.Join(frame[:last], ""), status) {
			t.Fatalf("want %q only at the bottom right: %q", status, frame)
		}
		if body != "" && !strings.Contains(frame[1], body) {
			t.Fatalf("want first line %q: %q", body, frame)
		}
	}
	dialog.Refresh(time.Unix(1, 0))
	check("run 1", "three")
	dialog.Apply(key.Key{Code: key.Up})
	content.Status = "stopping"
	check("stopping", "two")
	content.Previous = []Page{{Number: 1, Status: "first failed", Body: content.Body}}
	content.Status, content.Body = "run 2", Text("second")
	check("first failed", "two")
	dialog.Apply(key.Key{Code: key.End})
	check("run 2", "second")
	content.Previous = append(content.Previous, Page{Number: 2, Status: "second failed", Body: content.Body})
	content.Status, content.Body = "run 3", Text("")
	check("run 3", "")
	if len(dialog.rows) != 0 {
		t.Fatalf("a silent run inherited %q", dialog.rows)
	}
	dialog.Apply(key.Key{Code: key.Up})
	check("second failed", "second")
	content.Previous = []Page{content.Previous[1], {Number: 3, Status: "third silent"}}
	content.Status, content.Body = "run 4", Text("fourth")
	check("second failed", "second")
	dialog.Apply(key.Key{Code: key.PageDown})
	check("third silent", "")
	dialog.Apply(key.Key{Code: key.Down})
	check("run 4", "fourth")
	failure = errors.New("could not load")
	check(failure.Error(), "")
	failure = nil
	check("run 4", "fourth")
}

func TestScrolledOutputKeepsItsRenderWidthOnRefresh(t *testing.T) {
	var dialog *Dialog
	var widths []int
	content := Content{Body: func(columns int) []string {
		widths = append(widths, columns)
		return []string{"first", "second", "third", "fourth"}
	}}
	if err := showLiveInto(&dialog, func() (Content, error) {
		return content, nil
	}); err != nil {
		t.Fatal(err)
	}
	dialog.Refresh(time.Unix(1, 0))
	dialog.Frame(24, 5)
	widths = nil
	dialog.Refresh(time.Time{})
	if len(widths) != 1 || widths[0] != 15 {
		t.Fatalf("a refresh changed the width of the cached output: %v", widths)
	}
}

func showLiveInto(dialog **Dialog, load func() (Content, error)) error {
	var shown overlay.Content
	if err := ShowLive(func(content overlay.Content) { shown = content }, load); err != nil {
		return err
	}
	opened, isModal := shown.(*Dialog)
	if !isModal {
		return errors.New("ShowLive showed something other than a dialog")
	}
	*dialog = opened
	return nil
}
