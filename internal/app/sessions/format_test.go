package sessions

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/session"

	"crdx.org/oh/internal/app/store"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/internal/golden"
)

func TestGoldenASessionInAnOlderFormatIsRefusedWhereverItIsRead(t *testing.T) {
	var drawn strings.Builder
	directory := t.TempDir()
	workspace := work.At(t.TempDir())
	writeOutdatedJournal(t, directory, "able-dolphin")

	_, resumeError := LoadForResume(directory, workspace, "able-dolphin")
	_, forkError := GetForkSource(directory, workspace, "able-dolphin", "")
	var listed strings.Builder
	listingError := RefreshListing(directory, &listed, "able-dolphin")
	pickerError := ValidateFormats(directory)
	for _, refusal := range []error{resumeError, forkError, listingError, pickerError} {
		if refusal == nil {
			t.Fatal("expected the session in an older format to be refused everywhere it is read")
		}
	}

	_, _ = fmt.Fprintf(&drawn, "=== stored: resume ===\n%s", sayError(resumeError))
	_, _ = fmt.Fprintf(&drawn, "=== stored: fork ===\n%s", sayError(forkError))
	_, _ = fmt.Fprintf(&drawn, "=== stored: listing ===\n%s%s", listed.String(), sayError(listingError))
	_, _ = fmt.Fprintf(&drawn, "=== stored: picker ===\n%s", sayError(pickerError))

	directory = t.TempDir()
	writeJournalInFormat(t, directory, "able-dolphin", session.JournalFormat+1)
	_, aheadError := LoadForResume(directory, work.At(t.TempDir()), "able-dolphin")
	if aheadError == nil {
		t.Fatal("expected a session in a newer format to be refused")
	}
	_, _ = fmt.Fprintf(&drawn, "=== newer: resume ===\n%s", sayError(aheadError))

	golden.Assert(t, "format-refusal.txt", drawn.String())
}

func TestGoldenSeveralSessionsInAnotherFormatAreRefusedTogether(t *testing.T) {
	var drawn strings.Builder
	directory := t.TempDir()
	writeOutdatedJournal(t, directory, "able-dolphin")
	writeOutdatedJournal(t, directory, "brisk-otter")
	_, _ = fmt.Fprintf(&drawn, "=== older ===\n%s", sayError(ValidateFormats(directory)))

	writeJournalInFormat(t, directory, "calm-heron", session.JournalFormat+1)
	_, _ = fmt.Fprintf(&drawn, "=== older and one newer ===\n%s", sayError(ValidateFormats(directory)))

	writeJournalInFormat(t, directory, "dark-mamba", session.JournalFormat+1)
	_, _ = fmt.Fprintf(&drawn, "=== older and several newer ===\n%s", sayError(ValidateFormats(directory)))

	golden.Assert(t, "format-refusal-several.txt", drawn.String())
}

func TestASessionInAnOlderFormatLeavesEveryOtherSessionAlone(t *testing.T) {
	directory := t.TempDir()
	workspaceDir := t.TempDir()
	writeOutdatedJournal(t, directory, "able-dolphin")

	writer, err := store.Create(directory, store.Meta{WorkspaceDir: workspaceDir})
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.RecordEvent(agent.Event{Kind: agent.UserMessageEvent, Text: "begin"}); err != nil {
		t.Fatal(err)
	}
	if err := writer.CompleteTurn(session.TurnSummary{}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	if err := RefreshListing(directory, io.Discard, writer.GetName()); err != nil {
		t.Errorf("expected the current session's listing to refresh, got %v", err)
	}
	if _, err := LoadForResume(directory, work.At(workspaceDir), writer.GetName()); err != nil {
		t.Errorf("expected the current session to resume, got %v", err)
	}
	if _, err := GetForkSource(directory, work.At(workspaceDir), writer.GetName(), ""); err != nil {
		t.Errorf("expected the current session to be forked, got %v", err)
	}
}

func sayError(err error) string {
	if err == nil {
		return ""
	}

	return err.Error() + "\n"
}

func writeOutdatedJournal(t *testing.T, directory string, name string) {
	t.Helper()

	writeJournalInFormat(t, directory, name, 1)
}

func writeJournalInFormat(t *testing.T, directory string, name string, journalFormat int) {
	t.Helper()

	if err := os.MkdirAll(filepath.Join(directory, name), 0o700); err != nil {
		t.Fatal(err)
	}

	head := fmt.Sprintf(
		`{"kind":"head","time":"2026-08-01T00:00:00Z","version":%d,"id":%q,"name":%q}`+"\n",
		journalFormat, name, name,
	)
	path := filepath.Join(directory, name, "session.jsonl")
	if err := os.WriteFile(path, []byte(head), 0o600); err != nil {
		t.Fatal(err)
	}
}
