package umwelt

import (
	"errors"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/pkg/ui/document"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/overlay"
)

func TestGoldenLiveDialogKeepsThePageUntilTheReaderReturnsToTheEnd(t *testing.T) {
	const columns, lines = 50, 6
	rig := newEditingRigOfWidth(t, nil, "draft", columns)
	rig.drawn.Reset()
	rig.app.screen = output.NewTerminalOfSize(rig.drawn, columns, lines)
	now := startupDate
	rig.app.now = func() time.Time { return now }
	rig.app.show(rig.input)
	original := rig.drawn.String()
	text := "one\ntwo\nthree\nfour\nfive\nsix"
	var failure error
	reads := 0
	err := document.ShowLive(func(content overlay.Content) { rig.app.layers.Open(content, "") }, func() (document.Content, error) {
		reads++
		return document.Content{Title: "Output", Body: document.BuildText(text)}, failure
	})
	if err != nil {
		t.Fatal(err)
	}
	passes := map[string]func() string{}
	capture := func(name string) {
		t.Helper()
		rig.app.show(rig.input)
		screen := playScreenOfSize(t, rig.drawn.String(), columns, lines)
		passes[name] = func() string { return strings.Join(screen.onScreen(), "\n") }
	}
	capture("1. open at the beginning")
	rig.press(key.Key{Code: key.End})
	text += "\nseven\neight"
	capture("2. keys do not poll the source")
	if reads != 1 {
		t.Fatalf("%d reads before the first refresh", reads)
	}
	advance := func() {
		t.Helper()
		due := rig.app.getNextRefresh(now)
		if !due.After(now) || due.After(now.Add(time.Second)) {
			t.Fatalf("unexpected refresh time: %s", due)
		}
		now = due
	}
	advance()
	capture("3. following new lines")
	rig.press(key.Key{Code: key.Up})
	rig.press(key.Key{Code: key.Up})
	capture("4. reading earlier lines")
	failure = errors.New("output unavailable")
	advance()
	capture("4a. temporary failure")
	rig.press(key.Key{Code: key.End})
	failure = nil
	advance()
	capture("4b. reading position restored")
	text = "two\nthree\nfour\nfive\nsix\nseven\neight\nnine"
	advance()
	capture("5. first line dropped and more appended")
	text = "status\n" + text
	advance()
	capture("6. status prepended")
	rig.press(key.Key{Code: key.End})
	text += "\nten"
	advance()
	capture("7. following again")
	text = "restarted"
	advance()
	capture("8. shorter output")
	rig.press(key.Key{Code: key.Escape})
	rig.requireInput("draft")
	if reads != 8 || !rig.app.layers.GetNextRefresh().IsZero() {
		t.Fatalf("unexpected refresh after dismissal, %d reads", reads)
	}
	requireSameVisibleScreenOfSize(t, "live dialog closed", columns, lines, original, rig.drawn.String())
	compareWithGolden(t, "dialog-live", ".screen", passes)
}
