package umwelt

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/model"
	"crdx.org/oh/internal/app/sessions"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/sim"
	"crdx.org/oh/pkg/ui/key"
)

func TestGoldenAForkUsesTheModelOfItsChosenSource(t *testing.T) {
	compareWithGolden(t, "fork-model-selection", ".screen", map[string]func() string{
		"an older source keeps its frozen fast model, but -m can replace it": func() string {
			return forkWithAnUnlistedSourceModel(t)
		},
	})
}

func forkWithAnUnlistedSourceModel(t *testing.T) string {
	t.Helper()

	const sourceModel = "gpt-5.6-sol"
	const replacementModel = "jade"
	endpoint := sim.NewResponder(&sim.Scenario{Model: replacementModel}, func(request sim.Request) sim.Turn {
		return sim.Turn{Say: "Answer from " + request.Model + "."}
	})
	rig, _ := newEndpointRigOn(t, endpoint, sim.Responses)
	run := &startupRun{rig: rig, endpoint: endpoint}
	run.writeConfig(t, `[agent]
round_robin = ["opencode-go/jade@low", "opencode-go/jade@max"]
`+rotationBar)
	const sourceListing = `"codex":{"models":[{"id":"gpt-5.6-sol","efforts":["low","high"],"output":64000}]}`
	const replacementListing = `"opencode-go":{"models":[{"id":"jade","efforts":["low","high","max"],"output":64000,"wire":"responses"}]}`
	writeRotationData(t, run, "models.json", checkedModelCache("{"+sourceListing+","+replacementListing+"}"))
	first := run.run(t, "-p", "--yolo", "-m", "codex/"+sourceModel+"@low+fast", "source question")
	if !strings.Contains(first, "Answer from "+sourceModel+".") {
		t.Fatalf("the source did not answer:\n%s", first)
	}
	sourceName := run.onlySessionName(t)
	writeRotationData(t, run, "models.json", checkedModelCache("{"+replacementListing+"}"))
	writeRotationData(t, run, "seen_models.json", fmt.Appendf(nil, `{"version":%d,"providers":{}}`, model.SeenModelsFormat))

	conversation := rig.start("--yolo", "-m", "opencode-go/"+replacementModel+"@high", "different question")
	conversation.waitFor("Answer from " + replacementModel + ".")
	otherDrawing := rotationScreen(t, conversation, "Jade")
	conversation.typeText("/fork --from " + sourceName + pressEnter)
	conversation.waitFor("Answer from " + sourceModel + ".")
	inheritedDrawing := rotationScreen(t, conversation, "⚡")
	conversation.typeText("/fork -m opencode-go/" + replacementModel + "@max" + pressEnter)
	conversation.waitForCount("Answer from "+replacementModel+".", 2)
	overrideDrawing := rotationScreen(t, conversation, "Jade")
	conversation.quit()
	run.requireRotationEffort(t, "")
	assertForkModelSelections(t, run, sourceName)
	return otherDrawing + "\n\n" + inheritedDrawing + "\n\n" + overrideDrawing
}

func assertForkModelSelections(t *testing.T, run *startupRun, sourceName string) {
	t.Helper()

	stored := run.rig.storedSessions()
	if len(stored) != 4 {
		t.Fatalf("got %d sessions, want the source, the current session and two forks", len(stored))
	}
	inheritedSelection := model.Selection{Provider: model.CodexProvider, Model: "gpt-5.6-sol", Effort: "low", IsFast: true}
	overrideSelection := model.Selection{Provider: model.OpencodeGoProvider, Model: "jade", Effort: "max"}
	var selections []model.Selection
	for _, conversation := range stored {
		if strings.HasPrefix(firstUserMessage(conversation), "This session was forked from ") {
			selections = append(selections, sessions.ReadModelSelection(conversation))
		}
		if strings.HasPrefix(firstUserMessage(conversation), "This session was forked from "+sourceName+".") &&
			sessions.ReadModelSelection(conversation) != inheritedSelection {
			t.Error("the named source supplied context but not its model")
		}
	}
	if len(selections) != 2 || !slices.Contains(selections, inheritedSelection) || !slices.Contains(selections, overrideSelection) {
		t.Errorf("forks recorded %v, want %s and %s", selections, inheritedSelection, overrideSelection)
	}
}

func weightedRotationAfterExplicitModel(t *testing.T) string {
	t.Helper()

	const pressStash = "\x1b[115;6u"
	run := newStartupRun(t, `[agent]
round_robin = ["opencode-go/fake@low", "opencode-go/fake@low", "opencode-go/fake@high"]
`+rotationBar)
	conversation := run.rig.start("--yolo", "-m", "opencode-go/fake@max")
	conversation.waitFor(readyBanner)
	drawings := []string{rotationScreen(t, conversation, "Fake")}
	for i, previous := range []string{"", "low", "low", "high"} {
		if previous != "" {
			conversation.typeAndSettle("save this slot" + pressStash)
			conversation.requireShown("🗃️ 1")
		}
		run.requireRotationEffort(t, previous)
		conversation.typeText("/new" + pressEnter)
		conversation.waitForCount(readyBanner, i+2)
		run.requireRotationEffort(t, previous)
		drawings = append(drawings, rotationScreen(t, conversation, "Fake"))
	}
	conversation.quit()
	if len(run.rig.storedSessions()) != 3 || len(run.endpoint.GetRequests()) != 0 {
		t.Fatal("only the three stashed drafts should save sessions without asking the model")
	}
	return strings.Join(drawings, "\n\n")
}

func rotationWithAnOlderPreview(t *testing.T) string {
	t.Helper()

	run := newStartupRun(t, `[agent]
round_robin = ["opencode-go/fake@low", "opencode-go/fake@high", "opencode-go/fake@max"]
`+rotationBar, "First save.", "Second save.", "The old preview answered.", "The next slot answered.")
	olderPreview := run.rig.start("--yolo")
	olderPreview.waitFor(readyBanner)
	run.requireRotationEffort(t, "")
	for _, effort := range []string{"low", "high"} {
		run.run(t, "-p", "--yolo", "save a session")
		run.requireRotationEffort(t, effort)
	}

	olderPreview.typeText("send the old draft" + pressEnter)
	olderPreview.waitFor("The old preview answered.")
	run.requireRotationEffort(t, "high")
	olderDrawing := rotationScreen(t, olderPreview, "Fake")
	olderPreview.quit()
	next := run.rig.start("--yolo", "send on the next slot")
	next.waitFor("The next slot answered.")
	run.requireRotationEffort(t, "max")
	nextDrawing := rotationScreen(t, next, "Fake")
	next.quit()
	return olderDrawing + "\n\n" + nextDrawing
}

func stashWithBrokenRotationState(t *testing.T) string {
	t.Helper()

	const draft = "keep this despite the warning"
	const pressStash = "\x1b[115;6u"
	run := newStartupRun(t, startupRotation)
	conversation := run.rig.start("--yolo")
	conversation.waitFor(readyBanner)
	run.requireRotationEffort(t, "")
	writeRotationData(t, run, "model-round-robin.json", []byte("not json\n"))
	conversation.typeAndSettle(draft + pressStash)
	conversation.requireShown("🗃️ 1")
	warningRows := rotationWarningRows(t, conversation)
	warningDrawing := strings.Join(warningRows, "\n")
	conversation.quit()

	resumed := run.rig.start("-r", run.onlySessionName(t))
	resumed.waitFor(readyBanner)
	resumed.typeAndSettle(pressStash)
	resumed.requireShown(draft)
	restoredDrawing := rotationScreen(t, resumed, "Fake")
	resumed.typeAndSettle(clearInput)
	resumed.quit()
	if len(run.endpoint.GetRequests()) != 0 {
		t.Error("stashing and restoring a draft should not ask the model")
	}
	return warningDrawing + "\n\n" + restoredDrawing
}

func headlessWithBrokenRotationState(t *testing.T) string {
	t.Helper()

	const answer = "The saved session can still answer."
	run := newStartupRun(t, startupRotation, answer)
	if err := os.MkdirAll(run.statePath("data", "model-round-robin.json.lock"), 0o700); err != nil {
		t.Fatal(err)
	}
	output := run.run(t, "-p", "--yolo", "send a question")
	if !strings.Contains(output, rotationWarningPrefix()) || !strings.Contains(output, answer) || !strings.Contains(output, "[exit 0]") {
		t.Fatalf("the headless session did not warn and answer:\n%s", output)
	}
	run.requireRotationEffort(t, "")
	return strings.ReplaceAll(output, run.statePath(), "/state") + run.sessionModels(t)
}

func pasteImageOnFirstSave(t *testing.T, doesBreakRotation bool) string {
	t.Helper()

	run := newStartupRun(t, startupRotation)
	conversation := run.rig.start("--yolo")
	conversation.waitFor(readyBanner)
	run.requireRotationEffort(t, "")
	if doesBreakRotation {
		writeRotationData(t, run, "model-round-robin.json", []byte("not json\n"))
	}

	image := drawPNGFor(t, 2, 2)
	pastePNGThroughTerminal(conversation, image)
	path := requireFirstSavedImage(t, run, image)
	var rows []string
	if doesBreakRotation {
		rows = rotationWarningRows(t, conversation)
	} else {
		conversation.requireHidden(rotationWarningPrefix())
		run.requireRotationEffort(t, "low")
		rows = trimScreenRows(conversation.screen())
	}
	drawing := imagePasteWarningScreen(t, rows, path, doesBreakRotation)
	conversation.typeAndSettle(clearInput)
	conversation.quit()
	return drawing
}

func pastePNGThroughTerminal(conversation *interactiveSession, image []byte) {
	const report = "\x1b]" + key.ClipboardCode + ";type=read:status="
	const end = "\x1b\\"
	const open = report + "OK"
	const imageMediaType = "aW1hZ2UvcG5n"
	const closeReport = report + "DONE" + end
	password := ":pw=" + base64.StdEncoding.EncodeToString([]byte(rand.Text()))
	conversation.typeText(open + password + end + report + "DATA:mime=Lg==;" + imageMediaType + end + closeReport)
	conversation.waitFor("type=read" + password)
	conversation.typeAndSettle(open + end + report + "DATA:mime=" + imageMediaType + ";" + base64.StdEncoding.EncodeToString(image) + end + closeReport)
}

func requireFirstSavedImage(t *testing.T, run *startupRun, image []byte) string {
	t.Helper()

	stored := run.rig.storedSessions()
	if len(stored) != 1 || stored[0].CountMessages() != 0 || len(run.endpoint.GetRequests()) != 0 {
		t.Fatal("the paste should save one session without asking the model")
	}
	directory := run.statePath("sessions", stored[0].Name, "drops")
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("the paste left %d drops, want one", len(entries))
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	name := entries[0].Name()
	data, err := root.ReadFile(name)
	if err != nil || !bytes.Equal(data, image) {
		t.Fatalf("the pasted image did not survive: %v", err)
	}
	return filepath.Join(directory, name)
}

func imagePasteWarningScreen(t *testing.T, rows []string, path string, doesBreakRotation bool) string {
	t.Helper()

	modelRow := slices.IndexFunc(rows, func(row string) bool { return strings.Contains(row, "Fake") && strings.Contains(row, "─") })
	if modelRow < 0 || modelRow+2 >= len(rows) {
		t.Fatalf("no model bar and pasted draft in:\n%s", strings.Join(rows, "\n"))
	}
	if text := strings.TrimSpace(strings.Join(rows[modelRow+1:len(rows)-1], "")); text != path {
		t.Fatalf("the pasted input is %q, want %q", text, path)
	}
	if !doesBreakRotation {
		rows = rows[modelRow:]
		modelRow = 0
	}
	return strings.Join(rows[:modelRow+1], "\n") + "\n/state/sessions/<session>/drops/" + filepath.Base(path) + "\n" + rows[len(rows)-1]
}

func rotationWarningPrefix() string {
	prefix, _ := strings.CutSuffix(tr.RotationSaveFailure, ": %w")
	return prefix
}

func rotationWarningRows(t *testing.T, conversation *interactiveSession) []string {
	t.Helper()

	rows := conversation.screen()
	prefix := rotationWarningPrefix()
	at := slices.IndexFunc(rows, func(row string) bool { return strings.Contains(row, prefix) })
	if at < 0 {
		t.Fatalf("the rotation save failure was not shown:\n%s", strings.Join(rows, "\n"))
	}
	return trimScreenRows(rows[at:])
}

func trimScreenRows(rows []string) []string {
	for len(rows) > 0 && rows[len(rows)-1] == "" {
		rows = rows[:len(rows)-1]
	}
	return rows
}

func writeRotationData(t *testing.T, run *startupRun, name string, data []byte) {
	t.Helper()

	directory := run.statePath("data")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err := root.WriteFile(name, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
