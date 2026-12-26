package complete

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/ctl/analyse"
	"crdx.org/oh/internal/app/ctl/check"
	"crdx.org/oh/internal/app/ctl/gc"
	"crdx.org/oh/internal/app/ctl/migrate"
	"crdx.org/oh/internal/app/ctl/models"
	"crdx.org/oh/internal/app/ctl/regenerate"
	"crdx.org/oh/internal/app/ctl/render"
	"crdx.org/oh/internal/app/ctl/sessions"
	"crdx.org/oh/internal/app/location"
	"crdx.org/oh/internal/golden"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/session"
)

var usages = map[string]string{
	"analyse":    analyse.Usage,
	"check":      check.Usage,
	"gc":         gc.Usage,
	"migrate":    migrate.Usage,
	"models":     models.Usage,
	"regenerate": regenerate.Usage,
	"render":     render.Usage,
	"sessions":   sessions.Usage,
}

func TestOnlyACompletionRequestIsAnsweredAtAll(t *testing.T) {
	var out strings.Builder

	if Write(&out, []string{"sessions"}, usages) {
		t.Error("expected a command to be left to the command")
	}
	if Write(&out, []string{Flag}, usages) {
		t.Error("expected a bare flag to ask for nothing")
	}
	if !Write(&out, []string{Flag, kindCommand}, usages) {
		t.Error("expected a completion request to be answered")
	}
	if !strings.Contains(out.String(), "sessions\n") {
		t.Errorf("expected every command to be offered, got %q", out.String())
	}
}

func TestEveryCommandIsOffered(t *testing.T) {
	if got := listCompletions(kindCommand, "mod", usages, ""); !slices.Equal(got, []string{"models"}) {
		t.Errorf("got the commands %v", got)
	}
	if got := listCompletions(kindCommand, "s", usages, ""); !slices.Equal(got, []string{"sessions"}) {
		t.Errorf("got the commands %v", got)
	}
	if got := listCompletions("nonsense", "", usages, ""); got != nil {
		t.Errorf("expected nothing for an unknown kind, got %v", got)
	}
}

func TestEveryCommandOffersItsOwnOptions(t *testing.T) {
	got := listCompletions(kindOption, "-", usages, "sessions")
	if !slices.Contains(got, "-d") || !slices.Contains(got, "--delete") {
		t.Errorf("expected the sessions flags, got %v", got)
	}
	if got := listCompletions(kindOption, "--del", usages, "sessions"); !slices.Equal(got, []string{"--delete"}) {
		t.Errorf("expected the --delete flag, got %v", got)
	}
	if got := listCompletions(kindOption, "-", usages, "check"); !slices.Equal(got, []string{"--dry-run", "--fix", "--help", "-f", "-h", "-n"}) {
		t.Errorf("expected the check flags, got %v", got)
	}
	if got := listCompletions(kindOption, "-", usages, "nonsense"); got != nil {
		t.Errorf("expected nothing for an unknown command, got %v", got)
	}
}

func writeStoredJournal(t *testing.T, directory string, name string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Join(directory, name), 0o700); err != nil {
		t.Fatal(err)
	}

	head := fmt.Sprintf(`{"kind":"head","time":%q,"id":%q,"name":%q}`+"\n", "2026-01-01T00:00:00Z", name, name)
	if err := os.WriteFile(filepath.Join(directory, name, "session.jsonl"), []byte(head), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestGoldenWhatEachKindOffersMatchesTheGolden(t *testing.T) {
	directory := t.TempDir()
	t.Setenv(location.StateDirVariable, directory)

	sessionsDir := location.GetSessionsDir()
	for _, name := range []string{"able-dolphin", "chewy-sardine", "tame-impala"} {
		writeStoredJournal(t, sessionsDir, name)
	}

	requests := []struct {
		name string
		args []string
	}{
		{name: "commands", args: []string{Flag, kindCommand, ""}},
		{name: "commands beginning with a word", args: []string{Flag, kindCommand, "se"}},
		{name: "sessions", args: []string{Flag, kindSession, ""}},
		{name: "sessions beginning with a word", args: []string{Flag, kindSession, "able"}},
		{name: "sessions options beginning with a dash", args: []string{Flag, kindOption, "-", "sessions"}},
		{name: "sessions options beginning with a word", args: []string{Flag, kindOption, "--del", "sessions"}},
		{name: "check options beginning with a dash", args: []string{Flag, kindOption, "-", "check"}},
	}

	var drawn strings.Builder
	for _, request := range requests {
		fmt.Fprintf(&drawn, "=== %s ===\n", request.name)
		if !Write(&drawn, request.args, usages) {
			t.Fatalf("%s completion request was not recognised", request.name)
		}
	}

	golden.Assert(t, "completion.txt", drawn.String())
}

func TestAStoredSessionCompletesUntilItIsDeleted(t *testing.T) {
	stateDir := t.TempDir()
	t.Setenv(location.StateDirVariable, stateDir)

	directory := location.GetSessionsDir()

	writer, err := session.Create(directory, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.RecordEvent(agent.Event{Kind: agent.UserMessageEvent, Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	name := writer.GetName()
	if got := listCompletions(kindSession, "", usages, ""); !slices.Contains(got, name) {
		t.Errorf("expected the stored session to be offered, got %v", got)
	}

	if err := session.Delete(directory, name); err != nil {
		t.Fatal(err)
	}

	if got := listCompletions(kindSession, "", usages, ""); slices.Contains(got, name) {
		t.Errorf("expected the deleted session to be gone, got %v", got)
	}
}
