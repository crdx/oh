package sessions

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crdx.org/oh/internal/file"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/session"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/drops"
	"crdx.org/oh/internal/app/interrupt"
	"crdx.org/oh/internal/app/model"
	"crdx.org/oh/internal/app/store"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/app/work"
)

func TestAResumedSessionRestoresFastModeFromItsJournal(t *testing.T) {
	meta := store.Meta{Provider: model.CodexProvider, Model: "gpt-5.6-sol", Effort: "high"}
	fastSelection := ModelSelection(&store.Session{Meta: meta, Events: []agent.Event{model.FastModeEvent(true)}})
	if !fastSelection.IsFast || fastSelection.String() != "codex/gpt-5.6-sol@high+fast" {
		t.Errorf("got %s", fastSelection)
	}

	standardSelection := ModelSelection(&store.Session{Meta: meta})
	if standardSelection.IsFast || standardSelection.String() != "codex/gpt-5.6-sol@high" {
		t.Errorf("got %s", standardSelection)
	}
}

func TestAResumedSessionTakesTheModelItHoldsWithoutAskingTheModelList(t *testing.T) {
	heldChoice := model.Choice{
		Provider:        model.AnthropicProvider,
		ID:              "claude-opus-5",
		EffortLevels:    []string{"high"},
		MaxOutputTokens: 128_000,
	}
	resumedSession := &store.Session{Meta: store.Meta{
		Provider:    model.AnthropicProvider,
		Model:       "claude-opus-5",
		Effort:      "high",
		ModelChoice: &heldChoice,
	}}
	absentCachePath := filepath.Join(t.TempDir(), "models.json")
	absentSeenModelsPath := filepath.Join(t.TempDir(), "seen_models.json")

	got, err := ModelChoice(resumedSession, model.Choices(absentCachePath), absentSeenModelsPath, ModelSelection(resumedSession))
	if err != nil || got.MaxOutputTokens != heldChoice.MaxOutputTokens {
		t.Errorf("expected the held model, got %+v and %v", got, err)
	}
}

func TestASessionHoldingNoModelResumesOnAModelOnlySeen(t *testing.T) {
	absentCachePath := filepath.Join(t.TempDir(), "models.json")
	seenModelsPath := filepath.Join(t.TempDir(), "seen_models.json")
	seenModels := `{"version":2,"providers":{"anthropic":[{"id":"claude-opus-5","efforts":["high"],"output":128000}]}}`
	if err := os.WriteFile(seenModelsPath, []byte(seenModels), 0o600); err != nil {
		t.Fatal(err)
	}

	resumedSession := &store.Session{Meta: store.Meta{
		Provider: model.AnthropicProvider,
		Model:    "claude-opus-5",
		Effort:   "high",
	}}

	got, err := ModelChoice(resumedSession, model.Choices(absentCachePath), seenModelsPath, ModelSelection(resumedSession))
	if err != nil || got.MaxOutputTokens != 128_000 {
		t.Errorf("expected the model that was seen, got %+v and %v", got, err)
	}
}

func TestASessionHoldingNoModelAsksTheModelList(t *testing.T) {
	absentCachePath := filepath.Join(t.TempDir(), "models.json")
	absentSeenModelsPath := filepath.Join(t.TempDir(), "seen_models.json")
	selection := model.Selection{Provider: model.AnthropicProvider, Model: "claude-opus-5", Effort: "high"}

	for name, resumedSession := range map[string]*store.Session{
		"a new session":             nil,
		"a session holding nothing": {Meta: store.Meta{Provider: selection.Provider, Model: selection.Model}},
	} {
		if _, err := ModelChoice(resumedSession, model.Choices(absentCachePath), absentSeenModelsPath, selection); err == nil || !strings.Contains(err.Error(), "-u") {
			t.Errorf("%s: expected the model list to be asked and to know nothing, got %v", name, err)
		}
	}
}

func TestAForkUsesTheSourcesFrozenModelUnlessAnotherIsRequested(t *testing.T) {
	held := model.Choice{Provider: model.CodexProvider, ID: "gpt-5.6-sol", MaxOutputTokens: 128_000}
	source := storedForkSource(t, store.Meta{
		Provider: held.Provider, Model: held.ID, Effort: "low", ModelChoice: &held,
	}, model.FastModeEvent(false), model.FastModeEvent(true))
	offered := model.Choice{Provider: model.CodexProvider, ID: "gpt-5.6-luna", MaxOutputTokens: 64_000}
	choices := []model.Choice{offered}
	seenPath := filepath.Join(t.TempDir(), "seen_models.json")

	selection, choice, err := source.ChooseModel(model.Selection{}, choices, seenPath)
	want := model.Selection{Provider: held.Provider, Model: held.ID, Effort: "low", IsFast: true}
	if err != nil || selection != want || choice.ID != held.ID || choice.MaxOutputTokens != held.MaxOutputTokens {
		t.Fatalf("the source model was not inherited: %s, %+v, %v", selection, choice, err)
	}
	explicit := model.Selection{Provider: offered.Provider, Model: offered.ID, Effort: "high"}
	selection, choice, err = source.ChooseModel(explicit, choices, seenPath)
	if err != nil || selection != explicit || choice.ID != offered.ID || choice.MaxOutputTokens != offered.MaxOutputTokens {
		t.Fatalf("the explicit model was not selected: %s, %+v, %v", selection, choice, err)
	}
}

func TestAResumedConversationOpensInTheModeItWasLeftIn(t *testing.T) {
	leftCaps := caps.Read | caps.Git
	assumedCaps := caps.Read | caps.Write
	resumedSession := &store.Session{Events: []agent.Event{caps.ModeEvent(leftCaps)}}

	got, err := OpeningCaps(assumedCaps, false, resumedSession, false)
	if err != nil || got != leftCaps {
		t.Errorf("expected %s, got %s and %v", leftCaps.Flags(), got.Flags(), err)
	}

	got, err = OpeningCaps(assumedCaps, false, &store.Session{}, false)
	if err != nil || got != assumedCaps {
		t.Errorf("expected a silent session to leave %s alone, got %s and %v", assumedCaps.Flags(), got.Flags(), err)
	}

	got, err = OpeningCaps(assumedCaps, false, nil, false)
	if err != nil || got != assumedCaps {
		t.Errorf("expected a fresh conversation to keep %s, got %s and %v", assumedCaps.Flags(), got.Flags(), err)
	}
}

func TestAYoloConversationAlwaysOpensUnconfined(t *testing.T) {
	got, err := OpeningCaps(caps.Read|caps.Shell, false, nil, true)
	if err != nil || got != caps.Unconfined() {
		t.Errorf("a new conversation: got %s and %v, want %s", got.Flags(), err, caps.Unconfined().Flags())
	}

	leftBeforeItWasForced := &store.Session{Events: []agent.Event{caps.ModeEvent(caps.Read | caps.Shell | caps.Lookup)}}
	got, err = OpeningCaps(caps.Read|caps.Lookup, true, leftBeforeItWasForced, true)
	if want := caps.Read | caps.Shell | caps.Lookup; err != nil || got != want {
		t.Errorf("a resumed conversation: got %s and %v, want the mode it was left in, %s", got.Flags(), err, want.Flags())
	}

	if _, err := OpeningCaps(caps.Read, true, leftBeforeItWasForced, true); err == nil {
		t.Error("a resumed conversation was opened without the lookup it was left with")
	}
}

func TestAResumedConversationRestoresItsCustomToolGroups(t *testing.T) {
	mode := caps.NewModeWithGroups(caps.Read, "a", caps.ToolGroups{"a": {"weather"}})
	resumedSession := &store.Session{Events: []agent.Event{mode.Event("")}}

	if got, err := OpeningToolGroups("", false, resumedSession); err != nil || got != "a" {
		t.Errorf("got groups %q and %v", got, err)
	}
	if _, err := OpeningToolGroups("", true, resumedSession); err == nil {
		t.Error("expected another custom-tool mode to be refused")
	}
	if got, err := OpeningToolGroups("a", true, resumedSession); err != nil || got != "a" {
		t.Errorf("got groups %q and %v", got, err)
	}
}

func TestAResumedConversationCannotBeAskedForAnotherMode(t *testing.T) {
	leftCaps := caps.Read | caps.Git
	resumedSession := &store.Session{Events: []agent.Event{caps.ModeEvent(leftCaps)}}

	if _, err := OpeningCaps(caps.Read|caps.Shell, true, resumedSession, false); err == nil {
		t.Error("expected another mode to be refused")
	}

	got, err := OpeningCaps(leftCaps, true, resumedSession, false)
	if err != nil || got != leftCaps {
		t.Errorf("expected the mode it was left in to be allowed, got %s and %v", got.Flags(), err)
	}
}

func TestLoadingASessionThatCrashedMidWriteKeepsItsJournalReadable(t *testing.T) {
	directory := t.TempDir()
	workspaceDir := t.TempDir()
	writer, err := store.Create(directory, store.Meta{WorkspaceDir: workspaceDir})
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Event(agent.Event{Kind: agent.UserMessageEvent, Text: "completed"}); err != nil {
		t.Fatal(err)
	}
	if err := writer.CompleteTurn(session.TurnSummary{}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Event(agent.Event{Kind: agent.UserMessageEvent, Text: "unfinished"}); err != nil {
		t.Fatal(err)
	}
	name := writer.Name()
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	journal, err := os.OpenFile(filepath.Join(directory, name, "session.jsonl"), os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // the test's own session
	if err != nil {
		t.Fatal(err)
	}
	if _, err := journal.WriteString(`{"kind":"item","payl`); err != nil {
		t.Fatal(err)
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := LoadForResume(directory, work.At(workspaceDir), name, false); err != nil {
		t.Fatalf("expected the session to recover, got %v", err)
	}
	recovered, err := store.Read(directory, name)
	if err != nil {
		t.Fatalf("recovery left an unreadable journal: %v", err)
	}
	if !recovered.HasAbandonedTurn || recovered.HasIncompleteTurn {
		t.Errorf("unexpected recovery state: %+v", recovered)
	}
}

func TestLoadingACrashedSessionRebuildsAMissingTranscriptBeforeRecovery(t *testing.T) {
	directory := t.TempDir()
	workspaceDirectory := t.TempDir()
	writer, err := store.Create(directory, store.Meta{WorkspaceDir: workspaceDirectory})
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Event(agent.Event{Kind: agent.UserMessageEvent, Text: "completed message"}); err != nil {
		t.Fatal(err)
	}
	if err := writer.CompleteTurn(session.TurnSummary{}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Event(agent.Event{Kind: agent.UserMessageEvent, Text: "unfinished message"}); err != nil {
		t.Fatal(err)
	}
	name := writer.Name()
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	transcriptPath := filepath.Join(directory, name, "chat.md")
	if err := os.Remove(transcriptPath); err != nil {
		t.Fatal(err)
	}

	if _, err := LoadForResume(directory, work.At(workspaceDirectory), name, false); err != nil {
		t.Fatal(err)
	}
	transcript, err := os.ReadFile(transcriptPath) //nolint:gosec // the test's own transcript
	if err != nil {
		t.Fatal(err)
	}
	for _, wanted := range []string{"completed message", "unfinished message", "previous oh process ended unexpectedly"} {
		if !strings.Contains(string(transcript), wanted) {
			t.Errorf("rebuilt transcript omitted %q:\n%s", wanted, transcript)
		}
	}
}

func TestLoadingACrashedSessionAbandonsOnlyItsUncommittedProviderState(t *testing.T) {
	directory := t.TempDir()
	workspaceDir := t.TempDir()
	writer, err := store.Create(directory, store.Meta{WorkspaceDir: workspaceDir})
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Event(agent.Event{Kind: agent.UserMessageEvent, Text: "completed"}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Item(json.RawMessage(`{"turn":"completed"}`)); err != nil {
		t.Fatal(err)
	}
	if err := writer.CompleteTurn(session.TurnSummary{}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Event(agent.Event{Kind: agent.UserMessageEvent, Text: "unfinished"}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Event(agent.Event{Kind: agent.ModelMessageEvent, Text: "partial answer"}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Item(json.RawMessage(`{"turn":"unfinished"}`)); err != nil {
		t.Fatal(err)
	}
	name := writer.Name()
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	recovered, err := LoadForResume(directory, work.At(workspaceDir), name, false)
	if err != nil {
		t.Fatalf("expected the crashed session to recover, got %v", err)
	}
	if !recovered.CanResume() || !recovered.HasAbandonedTurn {
		t.Errorf("unexpected recovery state: %+v", recovered)
	}
	if len(recovered.Items) != 1 || string(recovered.Items[0]) != `{"turn":"completed"}` {
		t.Errorf("got provider items %s", recovered.Items)
	}
	if len(recovered.Events) != 4 {
		t.Fatalf("got recovered events %+v", recovered.Events)
	}
	lastEvent := recovered.Events[len(recovered.Events)-1]
	if lastEvent.Kind != agent.InterruptionEvent || interrupt.Reason(lastEvent) != "the previous oh process ended unexpectedly" {
		t.Errorf("got recovery event %+v", lastEvent)
	}

	again, err := LoadForResume(directory, work.At(workspaceDir), name, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Events) != len(recovered.Events) {
		t.Errorf("a second load recorded recovery again: %+v", again.Events)
	}
}

func TestGettingAForkSourcePreparesTheNewConversation(t *testing.T) {
	directory := t.TempDir()
	workspaceDirectory := t.TempDir()
	writer, err := store.Create(directory, store.Meta{WorkspaceDir: workspaceDirectory})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writer.Close() }()

	if err := writer.Event(agent.Event{Kind: agent.UserMessageEvent, Text: "begin"}); err != nil {
		t.Fatal(err)
	}

	forkSource, err := GetForkSource(directory, work.At(workspaceDirectory), writer.Name(), "focus on tests")
	if err != nil {
		t.Fatal(err)
	}
	wantSourceChatPath := filepath.Join(directory, writer.Name(), "chat.md")
	if forkSource.SourceChatPath != wantSourceChatPath {
		t.Errorf("got initial file %q, want %q", forkSource.SourceChatPath, wantSourceChatPath)
	}
	wantDroppedChatName := writer.Name() + ".chat.md"
	if forkSource.DroppedChatName != wantDroppedChatName {
		t.Errorf("got initial file name %q, want %q", forkSource.DroppedChatName, wantDroppedChatName)
	}
	newSessionDirectory := filepath.Join(directory, "new-otter")
	workspaceRoot, err := os.OpenRoot(workspaceDirectory)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = workspaceRoot.Close() }()
	keeper, err := drops.Open(
		file.New(workspaceRoot, func(string) error { return file.ErrReadOnly }),
		newSessionDirectory,
		func() error { return os.Mkdir(newSessionDirectory, 0o700) },
	)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = keeper.Close() }()
	destinationPath, err := forkSource.CopyChat(keeper)
	if err != nil {
		t.Fatal(err)
	}
	wantDestinationPath := filepath.Join(newSessionDirectory, "drops", wantDroppedChatName)
	if destinationPath != wantDestinationPath {
		t.Errorf("copied chat is %q, want %q", destinationPath, wantDestinationPath)
	}
	dropsRoot, err := os.OpenRoot(filepath.Dir(destinationPath))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dropsRoot.Close() }()
	copiedChat, err := dropsRoot.ReadFile(filepath.Base(destinationPath))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(copiedChat), "begin") {
		t.Errorf("copied chat does not contain the source conversation: %q", copiedChat)
	}
	wantMessage := forkSourcePrompt(writer.Name(), destinationPath) + "\n\nfocus on tests"
	initialUserMessage := forkSource.GetInitialUserMessage(forkSource.DroppedChatName)
	addedFilesMessage := "added files\n\n- /tmp/" + forkSource.DroppedChatName
	initialUserMessage = addedFilesMessage + "\n\n" + initialUserMessage + "\n\npiped prompt"
	gotMessage := forkSource.GetMessageWithChatAt(initialUserMessage, destinationPath)
	wantMessage = addedFilesMessage + "\n\n" + wantMessage + "\n\npiped prompt"
	if gotMessage != wantMessage {
		t.Errorf("got message %q, want %q", gotMessage, wantMessage)
	}

	forkSource, err = GetForkSource(directory, work.At(workspaceDirectory), writer.Name(), "")
	if err != nil {
		t.Fatal(err)
	}
	wantMessage = forkSourcePrompt(writer.Name(), destinationPath)
	if got := forkSource.GetInitialUserMessage(destinationPath); got != wantMessage {
		t.Errorf("got default message %q, want %q", got, wantMessage)
	}
}

func TestLoadingARunningSessionReportsThatItIsRunning(t *testing.T) {
	directory := t.TempDir()
	workspaceDir := t.TempDir()
	writer, err := store.Create(directory, store.Meta{WorkspaceDir: workspaceDir})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writer.Close() }()

	if err := writer.Event(agent.Event{Kind: agent.UserMessageEvent, Text: "begin"}); err != nil {
		t.Fatal(err)
	}

	if _, err := LoadForResume(directory, work.At(workspaceDir), writer.Name(), false); err == nil || err.Error() != fmt.Sprintf(tr.SessionRunning, writer.Name()) {
		t.Fatalf("expected the running session to be identified, got %v", err)
	}
}

func TestLoadingACompletedSessionSucceeds(t *testing.T) {
	directory := t.TempDir()
	workspaceDir := t.TempDir()
	writer, err := store.Create(directory, store.Meta{WorkspaceDir: workspaceDir})
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Event(agent.Event{Kind: agent.UserMessageEvent, Text: "begin"}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Item(json.RawMessage(`{"role":"user"}`)); err != nil {
		t.Fatal(err)
	}
	if err := writer.CompleteTurn(session.TurnSummary{}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := LoadForResume(directory, work.At(workspaceDir), writer.Name(), false); err != nil {
		t.Fatalf("expected the completed session to load: %v", err)
	}

	if _, err := LoadForResume(directory, work.At(t.TempDir()), writer.Name(), false); err == nil ||
		err.Error() != fmt.Sprintf(tr.SessionElsewhere, writer.Name(), workspaceDir) {
		t.Fatalf("expected a session of another workspace to be refused, got %v", err)
	}
}

func TestLoadingAnArchivedSessionRestoresItOnlyWhenForced(t *testing.T) {
	directory := t.TempDir()
	workspaceDir := t.TempDir()
	writer, err := store.Create(directory, store.Meta{WorkspaceDir: workspaceDir})
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Event(agent.Event{Kind: agent.UserMessageEvent, Text: "begin"}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Item(json.RawMessage(`{"role":"user"}`)); err != nil {
		t.Fatal(err)
	}
	if err := writer.CompleteTurn(session.TurnSummary{}); err != nil {
		t.Fatal(err)
	}
	name := writer.Name()
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := session.Archive(directory, name); err != nil {
		t.Fatal(err)
	}

	if _, err := LoadForResume(directory, work.At(workspaceDir), name, false); err == nil ||
		err.Error() != fmt.Sprintf(tr.SessionArchived, name, forceFlag) {
		t.Fatalf("expected an archived session to be refused without --force, got %v", err)
	}
	if !session.IsArchived(directory, name) {
		t.Fatal("a resume without --force restored the archived session")
	}

	if _, err := LoadForResume(directory, work.At(t.TempDir()), name, true); err == nil ||
		err.Error() != fmt.Sprintf(tr.SessionElsewhere, name, workspaceDir) {
		t.Fatalf("expected a session of another workspace to be refused, got %v", err)
	}
	if !session.IsArchived(directory, name) {
		t.Fatal("a refused resume restored the archived session")
	}

	resumedSession, err := LoadForResume(directory, work.At(workspaceDir), name, true)
	if err != nil {
		t.Fatalf("expected the archived session to load: %v", err)
	}
	if session.IsArchived(directory, name) {
		t.Fatal("the loaded session is still archived")
	}
	resumedWriter, err := OpenWriter(directory, resumedSession, store.Meta{})
	if err != nil {
		t.Fatalf("expected the restored session to open: %v", err)
	}
	if err := resumedWriter.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestASessionRecordedThroughALinkResumesInTheWorkspaceItNames(t *testing.T) {
	directory := t.TempDir()
	workspaceDir := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(workspaceDir, alias); err != nil {
		t.Fatal(err)
	}

	writer, err := store.Create(directory, store.Meta{WorkspaceDir: alias})
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Event(agent.Event{Kind: agent.UserMessageEvent, Text: "begin"}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Item(json.RawMessage(`{"role":"user"}`)); err != nil {
		t.Fatal(err)
	}
	if err := writer.CompleteTurn(session.TurnSummary{}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := LoadForResume(directory, work.At(workspaceDir), writer.Name(), false); err != nil {
		t.Errorf("unexpected error: %v", err)
	}

	if _, err := GetForkSource(directory, work.At(workspaceDir), writer.Name(), ""); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestAForkSourceOfAnotherWorkspaceIsRefused(t *testing.T) {
	directory := t.TempDir()
	workspaceDir := t.TempDir()
	writer, err := store.Create(directory, store.Meta{WorkspaceDir: workspaceDir})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writer.Close() }()

	if err := writer.Event(agent.Event{Kind: agent.UserMessageEvent, Text: "begin"}); err != nil {
		t.Fatal(err)
	}

	if _, err := GetForkSource(directory, work.At(t.TempDir()), writer.Name(), ""); err == nil ||
		err.Error() != fmt.Sprintf(tr.SessionElsewhere, writer.Name(), workspaceDir) {
		t.Fatalf("expected a session of another workspace to be refused, got %v", err)
	}
}

func TestNamingNoSessionResumesNothing(t *testing.T) {
	resumedSession, err := LoadForResume(t.TempDir(), work.At(t.TempDir()), "", false)
	if err != nil || resumedSession != nil {
		t.Errorf("expected nothing to resume, got %v and %v", resumedSession, err)
	}
}

func TestARunningSessionIsRefused(t *testing.T) {
	directory := t.TempDir()
	writer, err := store.Create(directory, store.Meta{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Item(json.RawMessage(`{"role":"user"}`)); err != nil {
		t.Fatal(err)
	}
	if err := writer.CompleteTurn(session.TurnSummary{}); err != nil {
		t.Fatal(err)
	}

	resumedSession := &store.Session{Name: writer.Name()}
	if _, err := OpenWriter(directory, resumedSession, store.Meta{}); err == nil || err.Error() != fmt.Sprintf(tr.SessionRunning, writer.Name()) {
		t.Fatalf("expected the running session to be refused, got %v", err)
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestResumeCommandNamesTheBinaryAndSession(t *testing.T) {
	if got := ResumeCommand("/usr/local/bin/oh", "able-dolphin"); got != "oh -r able-dolphin" {
		t.Errorf("got %q", got)
	}
}

func TestAResumedConversationOpensInTheConfinementItWasLeftIn(t *testing.T) {
	confined := &store.Session{Meta: store.Meta{}}
	yolo := &store.Session{Meta: store.Meta{Yolo: true}}

	got, err := OpeningConfinement(false, yolo)
	if err != nil || !got {
		t.Errorf("expected a yolo conversation to reopen without being asked again, got %v and %v", got, err)
	}

	got, err = OpeningConfinement(true, yolo)
	if err != nil || !got {
		t.Errorf("expected a yolo conversation to reopen when asked for again, got %v and %v", got, err)
	}

	got, err = OpeningConfinement(false, confined)
	if err != nil || got {
		t.Errorf("expected a sandboxed conversation to reopen sandboxed, got %v and %v", got, err)
	}

	if _, err := OpeningConfinement(true, confined); err == nil {
		t.Error("expected a sandboxed conversation to refuse being reopened without its sandbox")
	}

	got, err = OpeningConfinement(true, nil)
	if err != nil || !got {
		t.Errorf("expected a fresh conversation to open as asked, got %v and %v", got, err)
	}
}

func TestGoldenTheRefusalOfAConfinementChangeMatchesTheGolden(t *testing.T) {
	_, err := OpeningConfinement(true, &store.Session{Meta: store.Meta{}})
	if err == nil {
		t.Fatal("expected a sandboxed conversation to refuse being reopened without its sandbox")
	}

	comparePickerGolden(t, "confinement-refusal.txt", err.Error()+"\n")
}

func storedForkSource(t *testing.T, meta store.Meta, events ...agent.Event) *ForkSource {
	t.Helper()

	directory := t.TempDir()
	meta.WorkspaceDir = t.TempDir()
	writer, err := store.Create(directory, meta)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range append(events, agent.Event{Kind: agent.UserMessageEvent, Text: "begin"}) {
		if err := writer.Event(event); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	forkSource, err := GetForkSource(directory, work.At(meta.WorkspaceDir), writer.Name(), "")
	if err != nil {
		t.Fatal(err)
	}

	return forkSource
}

func TestAForkOpensInTheConfinementOfItsSource(t *testing.T) {
	waived := storedForkSource(t, store.Meta{Yolo: true})
	confined := storedForkSource(t, store.Meta{})

	if !ForkedConfinement(false, waived) {
		t.Error("a fork of a session outside the sandbox was confined")
	}
	if ForkedConfinement(false, confined) {
		t.Error("a fork of a confined session left the sandbox")
	}
	if !ForkedConfinement(true, confined) {
		t.Error("a fork asked to leave the sandbox stayed confined")
	}
	if ForkedConfinement(false, nil) || !ForkedConfinement(true, nil) {
		t.Error("a session that forks nothing did not keep what it was asked for")
	}
}

func TestAForkOpensInTheModeItsSourceWasLeftIn(t *testing.T) {
	mode := caps.NewModeWithGroups(caps.Read|caps.Git, "a", caps.ToolGroups{"a": {"weather"}, "b": {"tides"}})
	forkSource := storedForkSource(t, store.Meta{}, mode.Event(""))
	requestedCaps := caps.Read | caps.Write

	gotCaps, gotGroups := ForkedCaps(requestedCaps, "bc", false, "abc", forkSource)
	if gotCaps != caps.Read|caps.Git || gotGroups != "ac" {
		t.Errorf("got %s and groups %q, want rg and groups %q", gotCaps.Flags(), gotGroups, "ac")
	}

	gotCaps, gotGroups = ForkedCaps(requestedCaps, "b", true, "abc", forkSource)
	if gotCaps != requestedCaps || gotGroups != "b" {
		t.Errorf("a chosen mode gave way to the source's, got %s and groups %q", gotCaps.Flags(), gotGroups)
	}

	silentSource := storedForkSource(t, store.Meta{})
	gotCaps, gotGroups = ForkedCaps(requestedCaps, "b", false, "abc", silentSource)
	if gotCaps != requestedCaps || gotGroups != "b" {
		t.Errorf("a source with no recorded mode changed the request, got %s and groups %q", gotCaps.Flags(), gotGroups)
	}
}
