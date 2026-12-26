package terminal

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/internal/app/background"
	"crdx.org/oh/internal/app/graphics"
	"crdx.org/oh/internal/app/ptytest"
	"crdx.org/oh/internal/app/textsizing"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/tty"
)

const (
	backgroundReply = "\x1b]11;rgb:ffff/ffff/ffff\x1b\\"
	deviceReply     = "\x1b[?62;4c"
)

func answeringTerminal(t *testing.T, reply string) (*os.File, <-chan string) {
	t.Helper()

	t.Setenv(textsizing.WindowVariable, "1")
	t.Cleanup(style.ForceColour())

	controller, terminal := ptytest.OpenSized(t, 80, 24)
	asked := make(chan string, 1)
	go func() {
		question := make([]byte, len(background.Query+textsizing.Query+EndOfFeatureQuery))
		_, _ = io.ReadFull(controller, question)
		asked <- string(question)
		_, _ = controller.WriteString(reply)
	}()

	return terminal, asked
}

func TestTheTerminalIsAskedEverythingAtOnce(t *testing.T) {
	terminal, asked := answeringTerminal(t, backgroundReply+textsizing.SupportedReply+graphics.SupportedReply+deviceReply)

	got := DetectFeatures(terminal, terminal)

	want := Features{Background: style.LightBackground, HasTextSizing: true, HasGraphics: true}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if question := <-asked; question != background.Query+textsizing.Query+EndOfFeatureQuery {
		t.Errorf("the terminal was asked %q", question)
	}
}

func TestABackgroundReplyMayEndWithABell(t *testing.T) {
	terminal, _ := answeringTerminal(t, "\x1b]11;rgb:ffff/ffff/ffff\a"+deviceReply)

	if got := DetectFeatures(terminal, terminal); got != (Features{Background: style.LightBackground}) {
		t.Errorf("got %+v, want a light background", got)
	}
}

func TestATerminalThatOnlyNamesItselfCanDoNothingAndIsNotWaitedFor(t *testing.T) {
	terminal, _ := answeringTerminal(t, deviceReply)

	startedAt := time.Now()
	if got := DetectFeatures(terminal, terminal); got != (Features{Background: style.DarkBackground}) {
		t.Errorf("got %+v from a terminal that only named itself", got)
	}
	if waited := time.Since(startedAt); waited >= tty.ReplyTimeout {
		t.Errorf("waited %s for replies that had already ended", waited)
	}
}

func TestATerminalThatSaysNothingIsGivenUpOn(t *testing.T) {
	terminal, _ := answeringTerminal(t, "")

	if got := DetectFeatures(terminal, terminal); got != (Features{Background: style.DarkBackground}) {
		t.Errorf("got %+v from a silent terminal", got)
	}
}

func TestTextSizingIsAskedAboutOnlyInKitty(t *testing.T) {
	t.Setenv(textsizing.WindowVariable, "")

	if strings.Contains(buildFeatureQuery(), textsizing.Query) {
		t.Error("a terminal other than Kitty was asked about text sizing")
	}
}

func TestSomethingThatIsNotATerminalIsNeverAsked(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "screen"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()

	if got := DetectFeatures(file, file); got != (Features{Background: style.DarkBackground}) {
		t.Errorf("got %+v from something that is not a terminal", got)
	}
	if written, _ := os.ReadFile(file.Name()); len(written) != 0 {
		t.Errorf("wrote %q to something that is not a terminal", written)
	}
}

func TestAKeyTypedAmongTheRepliesNeitherSpoilsThemNorIsLost(t *testing.T) {
	terminal, _ := answeringTerminal(t, "c"+backgroundReply+"d"+graphics.SupportedReply+deviceReply)

	if got := DetectFeatures(terminal, terminal); got != (Features{Background: style.LightBackground, HasGraphics: true}) {
		t.Errorf("got %+v, want the typed keys to hide no answer", got)
	}

	reader := tty.NewReader(terminal)
	t.Cleanup(reader.Close)
	kept := make(chan string, 1)
	go func() {
		keys := make([]byte, 2)
		if _, err := io.ReadFull(reader, keys); err == nil {
			kept <- string(keys)
		}
	}()
	t.Cleanup(reader.Stop)

	select {
	case keys := <-kept:
		if keys != "cd" {
			t.Errorf("the next reader got %q, want the keys typed among the replies", keys)
		}
	case <-time.After(time.Second):
		t.Error("the keys typed among the replies were lost")
	}
}
