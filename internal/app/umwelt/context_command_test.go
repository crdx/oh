package umwelt

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/commands"
	"crdx.org/oh/internal/app/contextsource"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/terminal"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/pkg/ui/ansi"
	"crdx.org/oh/pkg/ui/key"
)

func TestContextShowsTheInstructionsSentBeforeResume(t *testing.T) {
	run := newConfigDirectoryRun(t, "Saved.")
	run.run(t, "-p", "--yolo", "save the session")
	name := run.onlySessionName(t)
	writeConfigDirectoryFile(t, filepath.Join(run.xdgDirectory, "SYSTEM.md"), relocatedConfigMarker)
	requests := run.endpoint.GetRequests()
	if len(requests) != 1 {
		t.Fatalf("expected just the original request, got %d", len(requests))
	}
	want := requests[0].Instructions
	if !strings.Contains(want, xdgConfigMarker) {
		t.Fatal("the original request did not carry the original system prompt")
	}
	var wantClipboard strings.Builder
	if err := terminal.Copy(&wantClipboard, want); err != nil {
		t.Fatal(err)
	}

	conversation := run.rig.start("-r", name, "/copy system-prompt")
	conversation.waitFor(fmt.Sprintf(tr.CopiedTarget, "system prompt"))
	if !strings.Contains(conversation.String(), wantClipboard.String()) {
		t.Error("/copy system-prompt did not copy the full original system prompt")
	}
	conversation.typeAndSettle("/ctx\r")
	conversation.waitFor(tr.PromptHeading)
	conversation.waitForShown(tr.SystemContextHeading)
	conversation.typeAndSettle("\x1b[B\r")
	conversation.waitForShown(xdgConfigMarker)
	conversation.requireHidden(relocatedConfigMarker)
	conversation.typeAndSettle(pressEscape)
	conversation.typeAndSettle(pressEscape)
	conversation.quit()
	if requests := run.endpoint.GetRequests(); len(requests) != 1 {
		t.Errorf("resuming sent %d more requests, want none", len(requests)-1)
	}
}

func TestContextResizesAndRestoresTheTerminal(t *testing.T) {
	rig := newInteractiveRig(t)
	conversation := rig.start("--yolo", "-m", "opencode-go/fake", "/ctx")
	conversation.waitFor(tr.PromptHeading)
	conversation.waitForShown("# Environment")
	before := conversation.Count(tr.PromptHeading)
	conversation.resize(resizedColumns, interactiveRows)
	conversation.waitForCount(tr.PromptHeading, before+1)
	conversation.typeAndSettle("\x1b[F\r\x1b[F")
	conversation.waitForShown("</available_skills>")
	conversation.typeAndSettle(pressEscape)
	conversation.typeAndSettle(pressEscape)
	if strings.Contains(conversation.String(), ansi.EnterAltScreen) {
		t.Error("the prompt replaced the conversation instead of overlaying it")
	}
	conversation.requireHidden("</available_skills>")
	conversation.typeAndSettle("a new draft")
	conversation.waitForShown("a new draft")
	conversation.typeAndSettle(clearInput)
	conversation.quit()
	if len(rig.storedSessions()) != 0 {
		t.Error("viewing the prompt should not create a session")
	}
}

func TestGoldenContextReadsThePromptAsText(t *testing.T) {
	const columns, lines = 64, 12
	const prompt = "# Environment\n\nKeep **these marks** and `this code`.\n\tAn indented line.\n" +
		"This sentence is wider than the whole screen. Read the rest of it on the next row.\n\n" +
		"# Project Context\n\n- First rule\n- Second rule\n- Third rule\n\n" +
		"# Skills\n\n<skills>\n\x1b[2J  A literal description.\n</skills>"

	rig := newEditingRigOfWidth(t, nil, "/ctx", columns)
	rig.drawn.Reset()
	rig.app.screen = output.NewTerminalOfSize(rig.drawn, columns, lines)
	set, err := commands.New(commands.Options{
		Workspace: work.At(t.TempDir()),
		GetContextSources: func() commands.ContextSources {
			return commands.ContextSources{
				SystemSources: []contextsource.Source{{Kind: contextsource.EnvironmentInstructions, EstimatedTokens: 500}},
				SystemPrompt:  prompt,
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rig.app.commands = fixtureRegistry(t, set)
	screens := map[string]func() string{}
	for _, step := range []struct {
		label string
		code  key.Code
	}{
		{"01. the list", key.Enter},
		{"02. the old source has no saved text", key.Enter},
		{"03. return to sources", key.Escape},
		{"04. the prompt chosen", key.End},
		{"05. first page", key.Enter},
		{"06. next page", key.PageDown},
		{"07. last page", key.End},
		{"08. first page again", key.Home},
		{"09. the list again", key.Escape},
		{"10. dismissed", key.Escape},
	} {
		rig.press(key.Key{Code: step.code})
		frame := playScreenOfSize(t, rig.drawn.String(), columns, lines)
		if frame.WasDrawnAboveTheScreen() || frame.WasScreenErasedWhole() {
			t.Fatalf("%s disturbed the screen", step.label)
		}
		screens[step.label] = func() string { return strings.Join(trimScreenRows(frame.text()), "\n") }
	}
	compareWithGolden(t, "context-command", ".screen", screens)
}
