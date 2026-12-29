package ctl

import (
	"os"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/location"
	"crdx.org/oh/internal/app/store"
	"crdx.org/oh/internal/golden"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/session"
)

func TestSessionListingsDoNotNeedTheDataLayoutLock(t *testing.T) {
	t.Setenv(location.StateDirVariable, t.TempDir())
	if err := os.Mkdir(location.GetDataDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(location.GetDataDir("layout.lock"), 0o700); err != nil {
		t.Fatal(err)
	}

	directory := location.GetSessionsDir()
	writer, err := store.Create(directory, store.Meta{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}

	if err := writer.RecordEvent(agent.Event{Kind: agent.UserMessageEvent, Text: "begin"}); err != nil {
		_ = writer.Close()
		t.Fatal(err)
	}

	for _, arguments := range [][]string{{"sessions", "--json"}, {"sessions", "--running"}} {
		if code := Run(arguments, nil); code != 0 {
			t.Errorf("%v exited with %d", arguments, code)
		}
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if code := Run([]string{"sessions", "--delete", writer.GetName()}, nil); code != 1 {
		t.Errorf("session deletion exited with %d, want 1", code)
	}
	if !session.Exists(directory, writer.GetName()) {
		t.Error("the session was deleted without checking the data layout")
	}
}

func TestGoldenUsageMatchesTheGolden(t *testing.T) {
	golden.Assert(t, "usage.txt", buildUsage(listCommands(nil)))
}

func TestEveryDescriptionIsTwentyThreeCharacters(t *testing.T) {
	commands := listCommands(nil)
	usages := []string{buildUsage(commands)}
	for _, command := range commands {
		usages = append(usages, command.usage)
	}

	for line := range strings.Lines(strings.Join(usages, "\n")) {
		name, description, hasDescription := strings.Cut(strings.TrimSpace(line), "  ")
		description = strings.TrimSpace(description)
		if hasDescription && len(description) != 23 {
			t.Errorf("expected %s to be described in 23 characters, got %d %q", name, len(description), description)
		}
	}
}
