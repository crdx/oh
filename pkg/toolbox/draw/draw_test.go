package draw_test

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/toolbox/draw"
)

type recordingCanvas struct {
	title     string
	frames    [][]string
	interval  time.Duration
	isLooping bool
}

func (*recordingCanvas) GetSize() (int, int) { return 34, 15 }

func (self *recordingCanvas) Show(title string, frames [][]string, interval time.Duration) {
	self.title, self.frames, self.interval = title, frames, interval
}

func (self *recordingCanvas) Loop(title string, frames [][]string, interval time.Duration) {
	self.Show(title, frames, interval)
	self.isLooping = true
}

func call(ctx context.Context, t *testing.T, subject tool.Tool, arguments string) (tool.ToolCallResult, error) {
	t.Helper()

	parsed, err := subject.Parse(arguments)
	if err != nil {
		return tool.ToolCallResult{}, err
	}
	return parsed.Exec(ctx)
}

func TestTheDescriptionShowsThePanelAtItsFullSize(t *testing.T) {
	description := draw.New(nil, &recordingCanvas{}).GetDescription()
	for _, want := range []string{
		"up to 34 columns by 15 rows",
		`such as \e[32m and \e[0m`,
		`
╭── Title ───────────────────────────╮
│ ....5...10...15...20...25...30..34 │ row 1
│                                    │ ⋮
│ ....5...10...15...20...25...30..34 │ row 15
╰────────────────────────────────────╯`,
	} {
		if !strings.Contains(description, want) {
			t.Errorf("%q is not in:\n%s", want, description)
		}
	}
}

func TestFramesAreDrawnWithTheColoursTheModelSpeltOut(t *testing.T) {
	canvas := &recordingCanvas{}
	result, err := call(t.Context(), t, draw.New(nil, canvas),
		`{"intent":"drawing a bird","title":" Bird ","frames":["\\e[32mgreen","\\x1b[31mred","\\033[34mblue","\u001b[35mreal"],"interval":250}`)
	if err != nil || len(result.State) == 0 {
		t.Fatalf("got %+v, %v", result, err)
	}
	want := [][]string{{"\x1b[32mgreen\x1b[0m"}, {"\x1b[31mred\x1b[0m"}, {"\x1b[34mblue\x1b[0m"}, {"\x1b[35mreal\x1b[0m"}}
	if canvas.title != "Bird" || canvas.interval != 250*time.Millisecond || !reflect.DeepEqual(canvas.frames, want) {
		t.Errorf("drew %+v", canvas)
	}
}

func TestTheResultSaysHowLongAnAnimationHasLeftToPlay(t *testing.T) {
	const suffix = "; drawing again before then would cut it short"
	for name, test := range map[string]struct {
		frames   int
		interval int
		want     string
	}{
		"a still":            {1, 500, "drawn"},
		"under a second":     {3, 300, "playing in the background for the next 0.6s" + suffix},
		"seconds":            {7, 1000, "playing in the background for the next 6s" + suffix},
		"minutes":            {2434, 50, "playing in the background for the next 2m 1s" + suffix},
		"the usual interval": {5, 0, "playing in the background for the next 2s" + suffix},
	} {
		t.Run(name, func(t *testing.T) {
			arguments, err := json.Marshal(draw.Args{
				Intent:   "drawing",
				Title:    "Bird",
				Frames:   slices.Repeat([]string{"a"}, test.frames),
				Interval: test.interval,
			})
			if err != nil {
				t.Fatal(err)
			}
			result, err := call(t.Context(), t, draw.New(nil, &recordingCanvas{}), string(arguments))
			if err != nil || result.Output != test.want {
				t.Errorf("got %q, %v, want %q", result.Output, err, test.want)
			}
		})
	}
}

func TestALoopSaysThatItNeverEndsOnItsOwn(t *testing.T) {
	for frames, want := range map[string]string{
		`["a"]`:     "drawn",
		`["a","b"]`: "looping in the background until you draw again or the user stops it",
	} {
		canvas := &recordingCanvas{}
		result, err := call(t.Context(), t, draw.New(nil, canvas), `{"intent":"drawing","title":"Bird","loop":true,"frames":`+frames+`}`)
		if err != nil || result.Output != want || !canvas.isLooping {
			t.Errorf("%s: got %q, %v, want %q; looping: %v", frames, result.Output, err, want, canvas.isLooping)
		}
	}
}

func TestFramesStayHalfASecondUnlessTheCallSaysOtherwise(t *testing.T) {
	canvas := &recordingCanvas{}
	if _, err := call(t.Context(), t, draw.New(nil, canvas), `{"intent":"drawing","title":"Bird","frames":["a","b"]}`); err != nil {
		t.Fatal(err)
	}
	if canvas.interval != 500*time.Millisecond {
		t.Errorf("each frame stays %v", canvas.interval)
	}
}

func TestACallThatCannotBeDrawnDrawsNothing(t *testing.T) {
	for name, test := range map[string]struct {
		arguments string
		want      string
	}{
		"no title":  {`{"intent":"drawing","title":" ","frames":["a"]}`, "title is required"},
		"no frames": {`{"intent":"drawing","title":"Bird","frames":[]}`, "there are no frames to draw"},
		"both":      {`{"intent":"drawing","title":"Bird","frames":["a"],"path":"bird.txt"}`, "give either frames or path, not both"},
		"too fast":  {`{"intent":"drawing","title":"Bird","frames":["a","b"],"interval":1}`, "the interval is 1 milliseconds"},
	} {
		t.Run(name, func(t *testing.T) {
			canvas := &recordingCanvas{}
			_, err := call(t.Context(), t, draw.New(nil, canvas), test.arguments)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("got %v, want %q", err, test.want)
			}
			if canvas.frames != nil {
				t.Errorf("drew %q", canvas.frames)
			}
		})
	}
}

func TestAStoppedCallDrawsNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	canvas := &recordingCanvas{}
	if _, err := call(ctx, t, draw.New(nil, canvas), `{"intent":"drawing","title":"Bird","frames":["a"]}`); err == nil || canvas.frames != nil {
		t.Errorf("got %v, having drawn %q", err, canvas.frames)
	}
}

func TestTheRowNamesThePictureAndNotItsContents(t *testing.T) {
	rendering := draw.Describe(draw.Args{Intent: "drawing a bird", Title: "Bird", Frames: []string{`\e[32m(o>`}})
	if want := (tool.CallRendering{Kind: "draw", Subject: "Bird", Intent: "Drawing a bird"}); !reflect.DeepEqual(rendering, want) {
		t.Errorf("got %+v", rendering)
	}
}
