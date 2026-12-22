package draw_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"crdx.org/oh/internal/file"
	"crdx.org/oh/pkg/toolbox/draw"
)

const callForFile = `{"intent":"drawing a bird","title":"Bird","path":"bird.txt"}`

func rootHolding(t *testing.T, text string) *file.Root {
	t.Helper()

	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "bird.txt"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return file.New(root, func(string) error { return file.ErrReadOnly })
}

func TestFramesInAFileAreDrawnAsTheyLook(t *testing.T) {
	for name, test := range map[string]struct {
		text string
		want [][]string
	}{
		"one frame":           {"(o>\n", [][]string{{"(o>"}}},
		"no last line break":  {"(o>\n%\n<o)", [][]string{{"(o>"}, {"<o)"}}},
		"blank rows":          {"\n\n(o>\n\n%\n\n<o)\n\n", [][]string{{"", "", "(o>", ""}, {"", "<o)", ""}}},
		"a blank frame":       {"(o>\n%\n%\n<o)\n", [][]string{{"(o>"}, {""}, {"<o)"}}},
		"outer separators":    {"%\n(o>\n%\n<o)\n%\n", [][]string{{"(o>"}, {"<o)"}}},
		"percentages":         {"50%\n % \n%%\n", [][]string{{"50%", " % ", "%%"}}},
		"colours spelt out":   {`\e[32m(o>`, [][]string{{"\x1b[32m(o>\x1b[0m"}}},
		"colours as they are": {"\x1b[32m(o>", [][]string{{"\x1b[32m(o>\x1b[0m"}}},
		"backslashes":         {`/\_/\`, [][]string{{`/\_/\`}}},
	} {
		t.Run(name, func(t *testing.T) {
			canvas := &recordingCanvas{}
			result, err := call(t.Context(), t, draw.New(rootHolding(t, test.text), canvas), callForFile)
			if err != nil || len(result.State) == 0 {
				t.Fatalf("got %+v, %v", result, err)
			}
			if !reflect.DeepEqual(canvas.frames, test.want) {
				t.Errorf("drew %q, want %q", canvas.frames, test.want)
			}
		})
	}
}

func TestAFileThatCannotBeDrawnDrawsNothing(t *testing.T) {
	for name, test := range map[string]struct {
		text string
		want string
	}{
		"empty":            {"", "there are no frames to draw"},
		"only blank":       {" \n\n", "there are no frames to draw"},
		"only a separator": {"%\n", "there are no frames to draw"},
		"too wide":         {"(o>\n%\n\n" + strings.Repeat("=", 35), "frame 2: row 2 is 35 columns wide"},
		"control":          {"\x1b]0;title\a", "row 1 holds a control character"},
		"not text":         {"\x9b31m", "bird.txt: file is not UTF-8 text"},
		"too large":        {strings.Repeat("%\n", 1024*1024/2) + "a", "bird.txt: file exceeds the 1M limit"},
	} {
		t.Run(name, func(t *testing.T) {
			canvas := &recordingCanvas{}
			_, err := call(t.Context(), t, draw.New(rootHolding(t, test.text), canvas), callForFile)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("got %v, want %q", err, test.want)
			}
			if canvas.frames != nil {
				t.Errorf("drew %q", canvas.frames)
			}
		})
	}
}

func TestDrawOpensOnlyWhatTheSessionMayRead(t *testing.T) {
	errDenied := errors.New("denied")
	root := rootHolding(t, "(o>")
	root.SetAccessRefusal(func(path string) error {
		if filepath.Base(path) == "bird.txt" {
			return errDenied
		}
		return nil
	})
	for path, want := range map[string]error{
		"bird.txt":     errDenied,
		"missing.txt":  fs.ErrNotExist,
		"../other.txt": file.ErrOutsideRoot,
	} {
		canvas := &recordingCanvas{}
		_, err := call(t.Context(), t, draw.New(root, canvas), `{"intent":"drawing","title":"Bird","path":"`+path+`"}`)
		if !errors.Is(err, want) || canvas.frames != nil {
			t.Errorf("%s: got %v having drawn %q, want %v", path, err, canvas.frames, want)
		}
	}
}
