package harness

import (
	"path/filepath"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/ansi"
	"crdx.org/oh/internal/app/commands"
	"crdx.org/oh/internal/app/contextsource"
	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/internal/app/key"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/sessions"
	"crdx.org/oh/internal/app/terminal"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/app/work"
)

func TestContextShowsTheInstructionsSentBeforeResume(t *testing.T) {
	run := newConfigDirectoryRun(t, "Saved.")
	run.run(t, "-p", "--yolo", "save the session")
	name := run.onlySessionName(t)
	writeConfigDirectoryFile(t, filepath.Join(run.xdgDirectory, "SYSTEM.md"), relocatedConfigMarker)
	rig := run.rig
	printed := runTestBinary(t, rig.binary, rig.workspace, rig.environment, "-p", "-r", name, "/ctx")
	clipboard := runTestBinary(t, rig.binary, rig.workspace, rig.environment, "-p", "-r", name, "/copy system-prompt")
	requests := run.endpoint.Requests()
	if len(requests) != 1 {
		t.Fatalf("expected just the original request, got %d", len(requests))
	}
	want := requests[0].Instructions
	printed = strings.TrimSuffix(printed, "\n"+sessions.ResumeCommand(rig.binary, name)+"\n")
	listing, body, found := strings.Cut(printed, "\n\n"+tr.PromptHeading+"\n\n")
	if !found || !strings.Contains(listing, tr.SystemContextHeading) || !strings.Contains(want, xdgConfigMarker) ||
		strings.TrimSuffix(body, "\n") != edit.Drawable(want) || strings.Contains(printed, relocatedConfigMarker) {
		t.Error("/ctx did not show the full original system prompt")
	}
	var wantClipboard strings.Builder
	if err := terminal.Copy(&wantClipboard, want); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(clipboard, wantClipboard.String()) {
		t.Error("/copy system-prompt did not copy the full original system prompt")
	}
}

func TestContextResizesAndRestoresTheTerminal(t *testing.T) {
	rig := newInteractiveRig(t)
	conversation := rig.start("--yolo", "-m", "opencode-go/fake", "/ctx")
	conversation.waitFor(tr.PromptHeading)
	conversation.requireShown("# Environment")
	before := conversation.Count(tr.PromptHeading)
	conversation.resize(resizedColumns, interactiveRows)
	conversation.waitForCount(tr.PromptHeading, before+1)
	conversation.requireShown("# No Sandbox")
	conversation.typeAndSettle("\x1b[B")
	conversation.requireShown("# Environment")
	conversation.typeAndSettle("\x1b[F")
	conversation.requireShown("</available_skills>")
	conversation.typeAndSettle(pressEscape)
	if strings.Contains(conversation.String(), ansi.EnterAltScreen) {
		t.Error("the prompt replaced the conversation instead of overlaying it")
	}
	conversation.requireHidden("</available_skills>")
	conversation.typeAndSettle("a new draft")
	conversation.requireShown("a new draft")
	conversation.typeAndSettle(clearInput)
	conversation.quit()
	if len(rig.storedSessions()) != 0 {
		t.Error("viewing the prompt should not create a session")
	}
}

func TestGoldenContextEndsWithThePromptAsText(t *testing.T) {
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
				SystemSources: []contextsource.Source{{Kind: contextsource.HarnessInstructions, EstimatedTokens: 500}},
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
		{"1. first page", key.Enter},
		{"2. next page", key.PageDown},
		{"3. last page", key.End},
		{"4. first page again", key.Home},
		{"5. dismissed", key.Escape},
	} {
		rig.press(key.Key{Code: step.code})
		frame := playScreenOfSize(t, rig.drawn.String(), columns, lines)
		if frame.WasDrawnAboveTheScreen() || frame.WasScreenErasedWhole() {
			t.Fatalf("%s disturbed the screen", step.label)
		}
		screens[step.label] = func() string { return strings.Join(trimmedScreenRows(frame.text()), "\n") }
	}
	compareWithGolden(t, "context-command", ".screen", screens)
}
