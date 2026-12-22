package command_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/pkg/tool/command"
)

type shownFrame struct {
	title string
	rows  []string
}

type recordingCanvas struct {
	columns int
	rows    int
	shown   []shownFrame
}

func (self *recordingCanvas) Size() (int, int) { return self.columns, self.rows }

func (self *recordingCanvas) Show(title string, rows []string) {
	self.shown = append(self.shown, shownFrame{title: title, rows: rows})
}

func drawingDeclaration(t *testing.T, body string) command.Declaration {
	t.Helper()

	return command.Declaration{
		Name:        "draw",
		Description: "draw a picture",
		Command:     []string{writeScript(t, body)},
	}
}

func TestACommandWithACanvasIsToldItsSize(t *testing.T) {
	hello := filepath.Join(t.TempDir(), "hello")
	subject, err := command.New(
		drawingDeclaration(t, `read -r hello; printf '%s\n' "$hello" > `+hello+`; goodbye done`),
		command.Options{Canvas: &recordingCanvas{columns: 77, rows: 22}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := call(t, subject, `{}`); err != nil {
		t.Fatal(err)
	}
	sent, _ := os.ReadFile(hello) //nolint:gosec // the test's own record of the hello
	if string(sent) != `{"arguments":{},"height":22,"type":"hello","width":77}`+"\n" {
		t.Errorf("sent %q", sent)
	}
}

func TestACommandWithoutACanvasIsToldNoSize(t *testing.T) {
	hello := filepath.Join(t.TempDir(), "hello")
	subject, err := command.New(
		drawingDeclaration(t, `read -r hello; printf '%s\n' "$hello" > `+hello+`; goodbye done`),
		command.Options{},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := call(t, subject, `{}`); err != nil {
		t.Fatal(err)
	}
	sent, _ := os.ReadFile(hello) //nolint:gosec // the test's own record of the hello
	if string(sent) != `{"arguments":{},"type":"hello"}`+"\n" {
		t.Errorf("sent %q", sent)
	}
}

func TestEachFrameIsShownUnderItsTitleOrElseTheToolsName(t *testing.T) {
	canvas := &recordingCanvas{columns: 7, rows: 3}
	subject, err := command.New(drawingDeclaration(t, `read -r hello
echo '{"type":"frame","text":"(o.o)"}'
echo '{"type":"frame","title":" Cat ","text":"\n/\\_/\\\n(o.o)\n > ^ <\n"}'
goodbye drew`), command.Options{Canvas: canvas})
	if err != nil {
		t.Fatal(err)
	}
	if output, err := call(t, subject, `{}`); err != nil || output != "drew" {
		t.Fatalf("got %q, %v", output, err)
	}
	want := []shownFrame{{"draw", []string{"(o.o)"}}, {"Cat", []string{`/\_/\`, "(o.o)", " > ^ <"}}}
	if !slices.EqualFunc(canvas.shown, want, func(got shownFrame, want shownFrame) bool {
		return got.title == want.title && slices.Equal(got.rows, want.rows)
	}) {
		t.Errorf("showed %q", canvas.shown)
	}
}

func TestAFrameThatDoesNotFitFailsTheCallWithTheCanvasSize(t *testing.T) {
	tests := map[string]struct {
		frame string
		want  string
	}{
		"too wide":       {`"text":"ok\nfar too wide"`, "row 2 is 12 columns wide; the panel is 5 columns by 2 rows"},
		"wide character": {`"text":"日本語"`, "row 1 is 6 columns wide; the panel is 5 columns by 2 rows"},
		"too tall":       {`"text":"a\nb\nc"`, "3 rows do not fit; the panel is 5 columns by 2 rows"},
		"control":        {`"text":"a\tb"`, "row 1 holds a control character"},
		"cursor code":    {`"text":"a\u001b[2Jb"`, "row 1 holds a control character"},
		"title code":     {`"text":"a\u001b]0;b\u0007"`, "row 1 holds a control character"},
		"broken colour":  {`"text":"a\u001b[31"`, "row 1 holds a control character"},
		"wide in colour": {`"text":"\u001b[31mfar too wide\u001b[0m"`, "row 1 is 12 columns wide; the panel is 5 columns by 2 rows"},
		"coloured title": {`"title":"\u001b[31ma","text":"ok"`, "the title holds a control character"},
		"title control":  {`"title":"a\u001b[2J","text":"ok"`, "the title holds a control character"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			canvas := &recordingCanvas{columns: 5, rows: 2}
			subject, err := command.New(drawingDeclaration(t, `read -r hello
echo '{"type":"frame",`+test.frame+`}'
goodbye drew`), command.Options{Canvas: canvas})
			if err != nil {
				t.Fatal(err)
			}
			_, err = call(t, subject, `{}`)
			if !errors.Is(err, command.ErrCommandFailed) || !strings.Contains(err.Error(), test.want) {
				t.Errorf("got %v, want %q", err, test.want)
			}
			if len(canvas.shown) != 0 {
				t.Errorf("showed %q", canvas.shown)
			}
		})
	}
}

func TestAFrameWithNoRoomForFramesFailsTheCall(t *testing.T) {
	subject, err := command.New(drawingDeclaration(t, `read -r hello
echo '{"type":"frame","text":"x"}'
goodbye drew`), command.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := call(t, subject, `{}`); !errors.Is(err, command.ErrCommandFailed) || !strings.Contains(err.Error(), "frame sent with no panel to draw in") {
		t.Errorf("got %v", err)
	}
}

func TestTheLatestPictureIsSavedAndRestored(t *testing.T) {
	declaration := drawingDeclaration(t, `read -r hello
echo '{"type":"frame","title":"Plan","text":"first"}'
echo '{"type":"frame","title":"Plan","text":"second\nrow"}'
goodbye drew`)
	subject, err := command.New(declaration, command.Options{Canvas: &recordingCanvas{columns: 9, rows: 3}})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := subject.Parse(`{}`)
	if err != nil {
		t.Fatal(err)
	}
	result, err := parsed.Exec(t.Context())
	if err != nil || len(result.State) == 0 {
		t.Fatalf("got state %q, %v", result.State, err)
	}

	resumed := &recordingCanvas{columns: 9, rows: 3}
	again, err := command.New(declaration, command.Options{Canvas: resumed})
	if err != nil {
		t.Fatal(err)
	}
	if err := again.Restore(result.State); err != nil {
		t.Fatal(err)
	}
	if len(resumed.shown) != 1 || resumed.shown[0].title != "Plan" || !slices.Equal(resumed.shown[0].rows, []string{"second", "row"}) {
		t.Errorf("restored %q", resumed.shown)
	}
}

func TestACallThatDrawsNothingSavesNothing(t *testing.T) {
	subject, err := command.New(drawingDeclaration(t, `read -r hello; goodbye done`), command.Options{Canvas: &recordingCanvas{columns: 9, rows: 3}})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := subject.Parse(`{}`)
	if err != nil {
		t.Fatal(err)
	}
	if result, err := parsed.Exec(t.Context()); err != nil || len(result.State) != 0 {
		t.Errorf("got state %q, %v", result.State, err)
	}
}

func TestColoursTakeNoWidthAndEndWithTheirRow(t *testing.T) {
	canvas := &recordingCanvas{columns: 5, rows: 4}
	subject, err := command.New(drawingDeclaration(t, `read -r hello
echo '{"type":"frame","text":"\u001b[1;38;5;205mhello\nworld\u001b[0m\nplain\n\u001b[31mr\u001b[mp"}'
goodbye drew`), command.Options{Canvas: canvas})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := call(t, subject, `{}`); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"\x1b[1;38;5;205mhello\x1b[0m",
		"\x1b[1;38;5;205mworld\x1b[0m\x1b[0m",
		"plain",
		"\x1b[31mr\x1b[mp\x1b[0m",
	}
	if len(canvas.shown) != 1 || !slices.Equal(canvas.shown[0].rows, want) {
		t.Errorf("showed %q", canvas.shown)
	}
}
