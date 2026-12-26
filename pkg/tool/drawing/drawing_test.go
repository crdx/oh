package drawing_test

import (
	"reflect"
	"testing"
	"time"

	"crdx.org/oh/pkg/tool/drawing"
)

type shownPicture struct {
	title     string
	frames    [][]string
	interval  time.Duration
	isLooping bool
}

type recordingCanvas struct {
	shown []shownPicture
}

func (*recordingCanvas) GetSize() (int, int) { return 9, 2 }

func (self *recordingCanvas) Show(title string, frames [][]string, interval time.Duration) {
	self.shown = append(self.shown, shownPicture{title, frames, interval, false})
}

func (self *recordingCanvas) Loop(title string, frames [][]string, interval time.Duration) {
	self.shown = append(self.shown, shownPicture{title, frames, interval, true})
}

func TestAPictureIsRefusedWhole(t *testing.T) {
	for name, test := range map[string]struct {
		picture drawing.Picture
		want    string
	}{
		"no frames": {drawing.Picture{Interval: 250}, "there are no frames to draw"},
		"too fast":  {drawing.Picture{Frames: []string{"a", "b"}, Interval: 49}, "the interval is 49 milliseconds; it must be from 50 to 60000"},
		"too slow":  {drawing.Picture{Frames: []string{"a", "b"}, Interval: 60_001}, "the interval is 60001 milliseconds; it must be from 50 to 60000"},
		"title":     {drawing.Picture{Title: "a\x1b[2J", Frames: []string{"a"}}, "the title holds a control character"},
		"still":     {drawing.Picture{Frames: []string{"far too wide"}}, "row 1 is 12 columns wide; the panel is 9 columns by 2 rows"},
		"one frame": {drawing.Picture{Frames: []string{"a", "a\nb\nc"}, Interval: 250}, "frame 2: 3 rows do not fit; the panel is 9 columns by 2 rows"},
	} {
		t.Run(name, func(t *testing.T) {
			canvas := &recordingCanvas{}
			state, err := drawing.NewPen(canvas).Draw(test.picture)
			if err == nil || err.Error() != test.want {
				t.Errorf("got %v, want %q", err, test.want)
			}
			if state != nil || len(canvas.shown) != 0 {
				t.Errorf("saved %s and showed %+v", state, canvas.shown)
			}
		})
	}
}

func TestAStillNeedsNoInterval(t *testing.T) {
	canvas := &recordingCanvas{}
	if _, err := drawing.NewPen(canvas).Draw(drawing.Picture{Title: "Plan", Frames: []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	if want := []shownPicture{{"Plan", [][]string{{"a"}}, 0, false}}; !reflect.DeepEqual(canvas.shown, want) {
		t.Errorf("showed %+v", canvas.shown)
	}
}

func TestOnlyAPenThatHasNotDrawnRestores(t *testing.T) {
	canvas := &recordingCanvas{}
	pen := drawing.NewPen(canvas)
	state, err := pen.Draw(drawing.Picture{Title: "Reel", Frames: []string{"a", "b"}, Interval: 250})
	if err != nil {
		t.Fatal(err)
	}
	if err := pen.Restore(state); err != nil {
		t.Fatal(err)
	}
	if want := []shownPicture{{"Reel", [][]string{{"a"}, {"b"}}, 250 * time.Millisecond, false}}; !reflect.DeepEqual(canvas.shown, want) {
		t.Errorf("showed %+v", canvas.shown)
	}

	resumed := &recordingCanvas{}
	if err := drawing.NewPen(resumed).Restore(state); err != nil {
		t.Fatal(err)
	}
	if want := []shownPicture{{"Reel", [][]string{{"a"}, {"b"}}, 0, false}}; !reflect.DeepEqual(resumed.shown, want) {
		t.Errorf("restored %+v", resumed.shown)
	}
}

func TestALoopIsRestoredAsAStill(t *testing.T) {
	canvas := &recordingCanvas{}
	state, err := drawing.NewPen(canvas).Draw(drawing.Picture{Title: "Reel", Frames: []string{"a", "b"}, Interval: 250, IsLooping: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := drawing.NewPen(canvas).Restore(state); err != nil {
		t.Fatal(err)
	}
	frames := [][]string{{"a"}, {"b"}}
	if want := []shownPicture{{"Reel", frames, 250 * time.Millisecond, true}, {"Reel", frames, 0, false}}; !reflect.DeepEqual(canvas.shown, want) {
		t.Errorf("showed %+v", canvas.shown)
	}
}

func TestAPictureSavedWithOneFrameIsRestored(t *testing.T) {
	canvas := &recordingCanvas{}
	if err := drawing.NewPen(canvas).Restore([]byte(`{"title":"Plan","rows":["a","b"]}`)); err != nil {
		t.Fatal(err)
	}
	if want := []shownPicture{{"Plan", [][]string{{"a", "b"}}, 0, false}}; !reflect.DeepEqual(canvas.shown, want) {
		t.Errorf("restored %+v", canvas.shown)
	}
	if err := drawing.NewPen(canvas).Restore([]byte("{")); err == nil {
		t.Error("a broken state was restored")
	}
}
