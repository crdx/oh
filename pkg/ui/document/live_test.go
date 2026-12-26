package document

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
	var view *View
	open := func() error {
		return showLiveInto(&view, func() (Content, error) {
			return Content{Title: "Example", Body: BuildText("the listing")}, failure
		})
	}
	if err := open(); !errors.Is(err, failure) || view != nil {
		t.Fatal("an initial failure should stay outside the dialog")
	}
	failure = nil
	if err := open(); err != nil {
		t.Fatal(err)
	}
	at := time.Unix(100, 0)
	view.Refresh(at)
	view.Frame(50, 6)
	failure = errors.New("no longer present")
	view.Refresh(time.Time{})
	if !strings.Contains(view.Frame(50, 6), style.FormatError(failure)) {
		t.Fatal("the old listing hid the failure")
	}
	failure = nil
	view.Refresh(time.Time{})
	if !strings.Contains(view.Frame(50, 6), "the listing") {
		t.Fatal("the next load did not replace the error")
	}
}

func TestChangingRowsUseAnUnambiguousAnchor(t *testing.T) {
	rows := []string{"old", "repeated", "repeated", "keep", "last", "more"}
	view := LoadLive(func() (Content, error) {
		current := rows
		return Content{Body: func(int) []string { return current }}, nil
	})
	view.Frame(30, 5)
	view.Apply(key.Key{Code: key.Down})
	rows = []string{"new", "before", "repeated", "repeated", "keep", "last", "more"}
	view.Refresh(time.Time{})
	view.Frame(30, 5)
	if view.offset != 2 {
		t.Fatalf("repeated lines moved the page to %d", view.offset)
	}
	rows = []string{"a", "b", "c", "d", "e", "f"}
	view.Refresh(time.Time{})
	view.Frame(30, 5)
	if view.offset != 2 {
		t.Fatal("without an anchor the page should keep its offset")
	}
}

func TestStartAtBottomFollowsUntilTheReaderScrollsAway(t *testing.T) {
	text := "one\ntwo\nthree\nfour\nfive\nsix\nseven"
	var view *View
	if err := showLiveInto(&view, func() (Content, error) {
		return Content{Body: BuildText(text), StartAtBottom: true}, nil
	}); err != nil {
		t.Fatal(err)
	}
	check := func(columns int, lines int, first string, last string) {
		t.Helper()
		view.Frame(columns, lines)
		page := view.rows[view.offset : view.offset+view.height]
		if page[0] != first || page[len(page)-1] != last {
			t.Fatalf("got %q, want %q through %q", page, first, last)
		}
	}
	view.Refresh(time.Unix(100, 0))
	check(30, 6, "four", "seven")
	check(24, 5, "five", "seven")
	text += "\neight"
	view.Refresh(time.Time{})
	check(24, 5, "six", "eight")
	view.Apply(key.Key{Code: key.Up})
	text += "\nnine"
	view.Refresh(time.Time{})
	check(24, 5, "five", "seven")
	check(32, 6, "five", "eight")
	view.Apply(key.Key{Code: key.End})
	text += "\nten"
	view.Refresh(time.Time{})
	check(32, 6, "seven", "ten")
	view.Apply(key.Key{Code: key.Home})
	check(32, 6, "one", "four")
}

func TestRefreshFailurePreservesBothReadingAndFollowing(t *testing.T) {
	for _, isFollowing := range []bool{false, true} {
		var view *View
		var failure error
		text := "one\ntwo\nthree\nfour\nfive\nsix\nseven"
		err := showLiveInto(&view, func() (Content, error) {
			return Content{Body: BuildText(text), StartAtBottom: true}, failure
		})
		if err != nil {
			t.Fatal(err)
		}
		view.Refresh(time.Unix(1, 0))
		view.Frame(40, 6)
		if !isFollowing {
			view.Apply(key.Key{Code: key.Up})
		}
		before := view.Frame(40, 6)
		failure = errors.New("try again")
		for range 2 {
			view.Refresh(time.Time{})
			if !strings.Contains(view.Frame(40, 6), style.FormatError(failure)) {
				t.Fatal("the failure was hidden")
			}
			view.Apply(key.Key{Code: key.Home})
		}
		failure = nil
		text += "\neight"
		view.Refresh(time.Time{})
		after := view.Frame(40, 6)
		if isFollowing && !strings.Contains(after, "eight") || !isFollowing && after != before {
			t.Errorf("following %t: recovery changed the reading position: %q", isFollowing, after)
		}
	}
}

func TestALiveStatusStaysWithItsText(t *testing.T) {
	var view *View
	var failure error
	content := Content{Title: "Task", Status: "run 1", Body: BuildText("one\ntwo\nthree\nfour\nfive"), StartAtBottom: true}
	if err := showLiveInto(&view, func() (Content, error) {
		return content, failure
	}); err != nil {
		t.Fatal(err)
	}
	check := func(status string, body string) {
		t.Helper()
		view.Refresh(time.Time{})
		frame := strings.Split(style.Strip(view.Frame(50, 5)), "\r\n")
		last := len(frame) - 1
		if !strings.HasSuffix(frame[last], " "+status+" ──╯") || strings.Contains(strings.Join(frame[:last], ""), status) {
			t.Fatalf("want %q only at the bottom right: %q", status, frame)
		}
		if body != "" && !strings.Contains(frame[1], body) {
			t.Fatalf("want first line %q: %q", body, frame)
		}
	}
	view.Refresh(time.Unix(1, 0))
	check("run 1", "three")
	view.Apply(key.Key{Code: key.Up})
	content.Status = "stopping"
	check("stopping", "two")
	content.Status, content.Body = "run 2", BuildText("second")
	check("run 2", "second")
	content.Status, content.Body = "run 3", BuildText("")
	check("run 3", "")
	if len(view.rows) != 0 {
		t.Fatalf("a silent run inherited %q", view.rows)
	}
	content.Status, content.Body = "run 4", BuildText("fourth")
	check("run 4", "fourth")
	failure = errors.New("could not load")
	check(failure.Error(), "")
	failure = nil
	check("run 4", "fourth")
}

func TestScrolledOutputKeepsItsRenderWidthOnRefresh(t *testing.T) {
	var view *View
	var widths []int
	content := Content{Body: func(columns int) []string {
		widths = append(widths, columns)
		return []string{"first", "second", "third", "fourth"}
	}}
	if err := showLiveInto(&view, func() (Content, error) {
		return content, nil
	}); err != nil {
		t.Fatal(err)
	}
	view.Refresh(time.Unix(1, 0))
	view.Frame(24, 5)
	widths = nil
	view.Refresh(time.Time{})
	if len(widths) != 1 || widths[0] != 15 {
		t.Fatalf("a refresh changed the width of the cached output: %v", widths)
	}
}

func showLiveInto(view **View, load func() (Content, error)) error {
	var shown overlay.Content
	if err := ShowLive(func(content overlay.Content) { shown = content }, load); err != nil {
		return err
	}
	opened, isDocument := shown.(*View)
	if !isDocument {
		return errors.New("ShowLive showed something other than a view")
	}
	*view = opened
	return nil
}
