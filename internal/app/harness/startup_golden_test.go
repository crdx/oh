package harness

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"crdx.org/oh/internal/sim"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/session"

	"crdx.org/oh/internal/app/backend"
	"crdx.org/oh/internal/app/config"
	"crdx.org/oh/internal/app/location"
	"crdx.org/oh/internal/app/pictures"
	"crdx.org/oh/internal/app/toolset"
	"crdx.org/oh/internal/app/tr"
)

var (
	startupBanner   = regexp.MustCompile(`Agent \S+ \S+ ready in \d+ms on \w+, \d+ \w+ \d+ with (.*) ⧸ ~[\d.]+Kt context\.`)
	resumeCommand   = regexp.MustCompile(`oh(?:\.covered)? -r [a-z]+-[a-z]+`)
	checkedAt       = regexp.MustCompile(`"checked":\s*"[^"]*"`)
	endpointAddress = regexp.MustCompile(`127\.0\.0\.1:\d+`)
	wrappedBanner   = regexp.MustCompile(`(?s)Agent [a-z]+-[a-z]+ \S+ ready in \d+ms on .*?context\.`)
)

func scrubStartup(text string) string {
	text = startupBanner.ReplaceAllString(text, "Agent <session> ready with $1 ⧸ <context>.")
	text = resumeCommand.ReplaceAllString(text, "oh -r <session>")
	return endpointAddress.ReplaceAllString(text, "127.0.0.1:<port>")
}

type startupRun struct {
	rig              *interactiveRig
	endpoint         *sim.Endpoint
	isRefusingModels atomic.Bool
	registryRequests atomic.Int32
}

func newStartupRun(t *testing.T, configBody string, answers ...string) *startupRun {
	t.Helper()

	turns := make([]sim.Turn, 0, len(answers))
	for _, answer := range answers {
		turns = append(turns, sim.Turn{Say: answer})
	}
	endpoint := sim.New(&sim.Scenario{Model: "fake", Turns: turns})

	self := &startupRun{endpoint: endpoint}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if strings.HasSuffix(request.URL.Path, "/models.dev/api.json") {
			self.registryRequests.Add(1)
		}
		if self.isRefusingModels.Load() && !strings.HasSuffix(request.URL.Path, "/chat/completions") {
			http.Error(writer, "listings are down", http.StatusServiceUnavailable)
			return
		}
		endpoint.ServeHTTP(writer, request)
	}))
	t.Cleanup(server.Close)

	stateDirectory := t.TempDir()
	self.rig = &interactiveRig{
		t:              t,
		binary:         buildTestBinary(t),
		workspace:      reachableWorkspaceDir(t),
		stateDirectory: stateDirectory,
		environment: append(
			interactiveEnvironment(t, stateDirectory),
			backend.EndpointVariable+"="+endpoint.Addresses(server.URL)[sim.Completions],
			"TERM=xterm-256color",
		),
		graphicsReply: deviceReply,
	}
	self.writeConfig(t, configBody)

	return self
}

func (self *startupRun) writeConfig(t *testing.T, body string) {
	t.Helper()

	writeRigConfig(t, self.rig, body)
}

func writeRigConfig(t *testing.T, rig *interactiveRig, body string) {
	t.Helper()

	directory := ""
	for _, variable := range rig.environment {
		if value, isConfig := strings.CutPrefix(variable, "XDG_CONFIG_HOME="); isConfig {
			directory = value
		}
	}
	path := filepath.Join(directory, "org.crdx", "oh", "config.toml")
	if err := os.WriteFile(path, fmt.Appendf(nil, "version = %d\n%s", config.Format, body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (self *startupRun) statePath(parts ...string) string {
	return filepath.Join(append([]string{self.rig.stateDirectory, "org.crdx", "oh"}, parts...)...)
}

func (self *startupRun) run(t *testing.T, arguments ...string) string {
	t.Helper()

	command := exec.CommandContext(t.Context(), self.rig.binary, arguments...) //nolint:gosec // running the binary under test
	command.Env = self.rig.environment
	command.Dir = self.rig.workspace
	output, err := command.CombinedOutput()

	status := "exit 0"
	if exitError, isExit := errors.AsType[*exec.ExitError](err); isExit {
		status = fmt.Sprintf("exit %d", exitError.ExitCode())
	} else if err != nil {
		t.Fatal(err)
	}

	return scrubStartup(fmt.Sprintf("$ oh %s\n%s[%s]\n", strings.Join(arguments, " "), output, status))
}

func (self *startupRun) refreshCount(t *testing.T, want int32) string {
	t.Helper()

	count := self.registryRequests.Load()
	if count != want {
		t.Fatalf("got %d model refreshes, want %d", count, want)
	}

	return fmt.Sprintf("model refreshes: %d\n", count)
}

func (self *startupRun) sessionModels(t *testing.T) string {
	t.Helper()

	var models strings.Builder
	for _, stored := range self.rig.storedSessions() {
		fmt.Fprintf(&models, "session model: %s/%s@%s\n", stored.Meta.Provider, stored.Meta.Model, stored.Meta.Effort)
	}

	return models.String()
}

func (self *startupRun) onlySessionName(t *testing.T) string {
	t.Helper()

	stored := self.rig.storedSessions()
	if len(stored) != 1 {
		t.Fatalf("got %d stored sessions, want one", len(stored))
	}

	return stored[0].Name
}

func (self *startupRun) ageModelList(t *testing.T) {
	t.Helper()

	path := self.statePath("data", "models.json")
	stale := time.Now().AddDate(0, 0, -1)
	data, err := os.ReadFile(path) //nolint:gosec // the test's own state
	if err != nil {
		t.Fatal(err)
	}
	aged := checkedAt.ReplaceAll(data, fmt.Appendf(nil, `"checked":%q`, stale.Format(time.RFC3339)))
	if string(aged) == string(data) {
		t.Fatal("the model list holds no check time to age")
	}
	if err := os.WriteFile(path, aged, 0o600); err != nil { //nolint:gosec // the test's own state
		t.Fatal(err)
	}
}

func TestGoldenStartupResolvesTheModelToUse(t *testing.T) {
	compareWithGolden(t, "startup-model-selection", ".txt", map[string]func() string{
		"a model named in full": func() string {
			run := newStartupRun(t, "", "Full answer.")
			return run.run(t, "-p", "--yolo", "-m", "opencode-go/fake", "a question") + run.sessionModels(t)
		},
		"a model named with an effort": func() string {
			run := newStartupRun(t, "", "Effort answer.")
			return run.run(t, "-p", "--yolo", "-m", "opencode-go/fake@low", "a question") + run.sessionModels(t)
		},
		"a model several providers offer": func() string {
			run := newStartupRun(t, "")
			return run.run(t, "-p", "--yolo", "-m", "fake", "a question") + run.sessionModels(t)
		},
		"a model nobody offers": func() string {
			run := newStartupRun(t, "")
			return run.run(t, "-p", "--yolo", "-m", "nonesuch", "a question") + run.sessionModels(t)
		},
		"a rotation save warning does not stop a headless turn": func() string {
			return headlessWithBrokenRotationState(t)
		},
		"a rotation naming an offered model": func() string {
			run := newStartupRun(t, "[agent]\nround_robin = [\"opencode-go/fake\"]\n", "Rotated answer.")
			answer := run.run(t, "-p", "--yolo", "a question")
			run.requireRotationEffort(t, "")
			return answer + run.sessionModels(t)
		},
		"an archived session resumes by name only when forced": func() string {
			run := newStartupRun(t, "", "First answer.", "Resumed answer.")
			first := run.run(t, "-p", "--yolo", "-m", "opencode-go/fake", "a question")
			name := run.onlySessionName(t)
			if err := session.Archive(run.statePath("sessions"), name); err != nil {
				t.Fatal(err)
			}
			refused := run.run(t, "-p", "-r", name, "another question")
			resumed := run.run(t, "-p", "-r", name, "-f", "another question")
			return strings.ReplaceAll(first+refused+resumed, name, "<session>")
		},
		"a rotation naming a model nobody offers": func() string {
			run := newStartupRun(t, "[agent]\nround_robin = [\"opencode-go/fake\", \"opencode-go/nonesuch\"]\n")
			return run.run(t, "-p", "--yolo", "a question") + run.sessionModels(t)
		},
		"a resumed session keeps its model over the rotation": func() string {
			run := newStartupRun(t, "", "First answer.", "Resumed answer.")
			first := run.run(t, "-p", "--yolo", "-m", "opencode-go/fake@low", "a question")
			name := run.onlySessionName(t)
			run.writeConfig(t, "[agent]\nround_robin = [\"opencode-go/fake@high\"]\n")
			refused := run.run(t, "-p", "-r", name, "another question")
			resumed := run.run(t, "-p", "-r", name, "-f", "another question")
			return strings.ReplaceAll(first+refused+resumed, name, "<session>") + run.sessionModels(t)
		},
		"a fork keeps its model unless explicitly changed": func() string {
			run := newStartupRun(t, startupRotation, "Source answer.", "Fork answer.", "Override answer.")
			first := run.run(t, "-p", "--yolo", "-m", "opencode-go/fake@max", "a question")
			name := run.onlySessionName(t)
			inherited := run.run(t, "-p", "--from", name, "carry on")
			overridden := run.run(t, "-p", "--from", name, "-m", "opencode-go/fake@medium", "carry on")
			run.requireRotationEffort(t, "")
			output := strings.ReplaceAll(first+inherited+overridden, name, "<source>")
			output = strings.ReplaceAll(output, "\n \n", "\n\n")
			return regexp.MustCompile(`/[^\s]+/<source>\.chat\.md`).ReplaceAllString(output, "/drops/<source>.chat.md") + run.sessionModels(t)
		},
		"yesterday's model list refreshes once today": func() string {
			run := newStartupRun(t, "", "First answer.", "Refreshed answer.", "Cached answer.")
			first := run.run(t, "-p", "--yolo", "-m", "opencode-go/fake", "a question") + run.refreshCount(t, 1)
			run.ageModelList(t)
			refreshed := run.run(t, "-p", "--yolo", "-m", "opencode-go/fake", "a question") + run.refreshCount(t, 2)
			cached := run.run(t, "-p", "--yolo", "-m", "opencode-go/fake", "a question") + run.refreshCount(t, 2)
			return first + refreshed + cached + run.sessionModels(t)
		},
		"yesterday's model list that cannot be refreshed waits until tomorrow": func() string {
			run := newStartupRun(t, "", "First answer.", "Unrefreshed answer.", "Cached answer.", "Recovered answer.")
			first := run.run(t, "-p", "--yolo", "-m", "opencode-go/fake", "a question") + run.refreshCount(t, 1)
			run.ageModelList(t)
			run.isRefusingModels.Store(true)
			failed := run.run(t, "-p", "--yolo", "-m", "opencode-go/fake", "a question") + run.refreshCount(t, 2)
			cached := run.run(t, "-p", "--yolo", "-m", "opencode-go/fake", "a question") + run.refreshCount(t, 2)
			run.ageModelList(t)
			run.isRefusingModels.Store(false)
			recovered := run.run(t, "-p", "--yolo", "-m", "opencode-go/fake", "a question") + run.refreshCount(t, 3)
			return first + failed + cached + recovered + run.sessionModels(t)
		},
	})
}

const startupRotation = `[agent]
round_robin = ["opencode-go/fake@low", "opencode-go/fake@high"]
` + rotationBar

const rotationBar = `[bar.top]
left = [{ segment = "active-model" }]
center = []
right = []
[bar.bottom]
left = [{ segment = "stash-count" }]
center = []
right = []
`

func (self *startupRun) requireRotationEffort(t *testing.T, want string) {
	t.Helper()

	root, err := os.OpenRoot(self.statePath("data"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	data, err := root.ReadFile("model-round-robin.json")
	if want == "" && errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	var cursor struct {
		Last struct {
			Effort string `json:"Effort"`
		} `json:"last"`
	}
	if err := json.Unmarshal(data, &cursor); err != nil {
		t.Fatal(err)
	}
	if cursor.Last.Effort != want {
		t.Fatalf("the rotation recorded effort %q, want %q", cursor.Last.Effort, want)
	}
}

func TestGoldenTheModelRotationWaitsForTheFirstSave(t *testing.T) {
	compareWithGolden(t, "rotation-persistence", ".screen", map[string]func() string{
		"a pasted image saves the first rotation slot without starting a turn": func() string {
			return pasteImageOnFirstSave(t, false)
		},
		"a pasted image stays usable when its first save cannot advance the rotation": func() string {
			return pasteImageOnFirstSave(t, true)
		},
		"a rotation save failure leaves the draft session usable": func() string {
			return stashWithBrokenRotationState(t)
		},
		"an older preview cannot rewind newer saves": func() string {
			return rotationWithAnOlderPreview(t)
		},
		"/new after an explicit model visits both weighted slots and wraps on save": func() string {
			return weightedRotationAfterExplicitModel(t)
		},
		"an empty launch and /new leave the next slot untouched": func() string {
			run := newStartupRun(t, startupRotation)
			conversation := run.rig.start("--yolo")
			conversation.waitFor(readyBanner)
			run.requireRotationEffort(t, "")
			conversation.typeText("/new" + pressEnter)
			conversation.waitForCount(readyBanner, 2)
			run.requireRotationEffort(t, "")
			drawing := rotationScreen(t, conversation, "Fake")
			conversation.quit()
			if len(run.rig.storedSessions()) != 0 || len(run.endpoint.Requests()) != 0 {
				t.Fatal("leaving an empty session should not save a session or ask the model")
			}
			return drawing
		},
		"a bare fork keeps its model and a stashed draft saves the next slot": func() string {
			return stashWithModelRotation(t)
		},
	})
}

func stashWithModelRotation(t *testing.T) string {
	t.Helper()

	const draft = "keep this for later"
	const pressStash = "\x13"
	run := newStartupRun(t, startupRotation, "Source answer.", "Fork answer.")
	conversation := run.rig.start("--yolo", "first question")
	conversation.waitFor("Source answer.")
	run.requireRotationEffort(t, "low")
	source := run.onlySessionName(t)
	conversation.typeText("/fork" + pressEnter)
	conversation.waitFor("Fork answer.")
	run.requireRotationEffort(t, "low")
	forkDrawing := rotationScreen(t, conversation, "Fake")
	conversation.typeText("/new" + pressEnter)
	conversation.waitForCount(readyBanner, 3)
	run.requireRotationEffort(t, "low")
	conversation.typeAndSettle(draft + pressStash)
	conversation.requireShown("🗃️ 1")
	run.requireRotationEffort(t, "high")
	stashDrawing := rotationScreen(t, conversation, "Fake")
	conversation.quit()

	stashedName := requireSavedRotationDraft(t, run, source)
	resumed := run.rig.start("-r", stashedName)
	resumed.waitFor(readyBanner)
	resumed.requireShown("🗃️ 1")
	resumed.typeAndSettle(pressStash)
	resumed.requireShown(draft)
	restoredDrawing := rotationScreen(t, resumed, "Fake")
	resumed.typeAndSettle(clearInput)
	resumed.quit()
	if count := len(run.endpoint.Requests()); count != 2 {
		t.Errorf("the two prompts made %d requests after stashing and restoring, want 2", count)
	}
	run.requireRotationEffort(t, "high")
	return forkDrawing + "\n\n" + stashDrawing + "\n\n" + restoredDrawing
}

func requireSavedRotationDraft(t *testing.T, run *startupRun, source string) string {
	t.Helper()

	stored := run.rig.storedSessions()
	if len(stored) != 3 {
		t.Fatalf("got %d sessions, want the source, fork and stashed draft", len(stored))
	}
	var stashedName string
	for _, conversation := range stored {
		if conversation.Meta.Effort == "high" && conversation.Messages() == 0 {
			stashedName = conversation.Name
			continue
		}
		if conversation.Meta.Effort != "low" || conversation.Name == source && firstUserMessage(conversation) != "first question" ||
			conversation.Name != source && !strings.Contains(firstUserMessage(conversation), "This session was forked from "+source) {
			t.Fatalf("unexpected session %s: %s, %q", conversation.Name, conversation.Meta.Effort, firstUserMessage(conversation))
		}
	}
	if stashedName == "" {
		t.Fatal("no session was saved for the stashed draft")
	}
	return stashedName
}

func rotationScreen(t *testing.T, conversation *interactiveSession, modelLabel string) string {
	t.Helper()

	rows := conversation.screen()
	last := slices.IndexFunc(rows, func(row string) bool { return strings.Contains(row, modelLabel) && strings.Contains(row, "─") })
	if last < 0 || last+2 >= len(rows) {
		t.Fatalf("no active model bar in:\n%s", strings.Join(rows, "\n"))
	}
	return strings.Join(rows[last:last+3], "\n")
}

func TestGoldenDailyModelRefreshRecovery(t *testing.T) {
	compareWithGolden(t, "daily-model-refresh", ".txt", map[string]func() string{
		"a cold start cannot hide a refresh failure": func() string {
			run := newStartupRun(t, "", "Recovered answer.")
			run.isRefusingModels.Store(true)
			failed := run.run(t, "-p", "--yolo", "-m", "opencode-go/fake", "a question") + run.refreshCount(t, 1)
			run.isRefusingModels.Store(false)
			recovered := run.run(t, "-p", "--yolo", "-m", "opencode-go/fake", "a question") + run.refreshCount(t, 2)
			return failed + recovered + run.sessionModels(t)
		},
		"a corrupt cache is replaced even on the same day": func() string {
			run := newStartupRun(t, "", "First answer.", "Recovered answer.")
			first := run.run(t, "-p", "--yolo", "-m", "opencode-go/fake", "a question") + run.refreshCount(t, 1)
			if err := os.WriteFile(run.statePath("data", "models.json"), []byte("not JSON"), 0o600); err != nil {
				t.Fatal(err)
			}
			recovered := run.run(t, "-p", "--yolo", "-m", "opencode-go/fake", "a question") + run.refreshCount(t, 2)
			return first + recovered + run.sessionModels(t)
		},
		"an explicit update forces a refresh and keeps the next launch quiet": func() string {
			run := newStartupRun(t, "", "Cached answer.")
			first := run.run(t, "-u") + run.refreshCount(t, 1)
			forced := run.run(t, "-u") + run.refreshCount(t, 2)
			cached := run.run(t, "-p", "--yolo", "-m", "opencode-go/fake", "a question") + run.refreshCount(t, 2)
			return strings.ReplaceAll(first+forced+cached, run.statePath(), "/state") + run.sessionModels(t)
		},
		"resuming refreshes the list and draws added and removed models": func() string {
			run := newStartupRun(t, "", "First answer.", "Resumed answer.")
			first := run.run(t, "-p", "--yolo", "-m", "opencode-go/fake", "a question") + run.refreshCount(t, 1)
			name := run.onlySessionName(t)
			run.ageModelList(t)
			run.listPreviousModel(t)
			resumed := run.run(t, "-p", "-r", name, "another question") + run.refreshCount(t, 2)
			return strings.ReplaceAll(first+resumed, name, "<session>") + run.sessionModels(t)
		},
		"a fresh start draws added and removed models apart from the banner": func() string {
			run := newStartupRun(t, "", "Fresh answer.")
			run.run(t, "-u")
			run.ageModelList(t)
			run.listPreviousModel(t)
			fresh := run.run(t, "-p", "--yolo", "-m", "opencode-go/fake", "a question") + run.refreshCount(t, 2)
			return fresh + run.sessionModels(t)
		},
		"an explicit update draws added and removed models with one blank before the stored path": func() string {
			run := newStartupRun(t, "")
			run.run(t, "-u")
			run.listPreviousModel(t)
			updated := run.run(t, "-u") + run.refreshCount(t, 2)
			return strings.ReplaceAll(updated, run.statePath(), "/state")
		},
		"an interactive start draws added and removed models apart from the banner": func() string {
			run := newStartupRun(t, "")
			run.run(t, "-u")
			run.ageModelList(t)
			run.listPreviousModel(t)
			conversation := run.rig.start("--yolo", "-m", "opencode-go/fake")
			conversation.waitFor(readyBanner)
			opening := openingRows(t, conversation)
			conversation.quit()
			return opening + run.refreshCount(t, 2)
		},
		"a picked model draws added and removed models apart from the banner": func() string {
			run := newStartupRun(t, "")
			run.run(t, "-u")
			run.ageModelList(t)
			run.listPreviousModel(t)
			conversation := run.rig.start("--yolo", "-m")
			conversation.waitFor("Identifier")
			conversation.typeText(pressEnter)
			conversation.waitFor(readyBanner)
			opening := openingRows(t, conversation)
			conversation.quit()
			return opening + run.refreshCount(t, 2)
		},
		"a new session draws added and removed models apart from its banner": func() string {
			run := newStartupRun(t, "[agent]\nmodel = \"opencode-go/fake\"\n")
			run.run(t, "-u")
			conversation := run.rig.start("--yolo", "-m", "opencode-go/fake")
			conversation.waitFor(readyBanner)
			run.ageModelList(t)
			run.listPreviousModel(t)
			conversation.typeText("/new" + pressEnter)
			conversation.waitForCount(readyBanner, 2)
			opening := openingRows(t, conversation)
			conversation.quit()
			return opening + run.refreshCount(t, 2)
		},
	})
}

func (self *startupRun) listPreviousModel(t *testing.T) {
	t.Helper()

	root, err := os.OpenRoot(self.statePath("data"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	data, err := root.ReadFile("models.json")
	if err != nil {
		t.Fatal(err)
	}
	previous := bytes.ReplaceAll(data, []byte(`"id": "fake"`), []byte(`"id": "previous-model"`))
	if bytes.Equal(data, previous) {
		t.Fatal("the model list holds no model to replace")
	}
	if err := root.WriteFile("models.json", previous, 0o600); err != nil {
		t.Fatal(err)
	}
}

func openingRows(t *testing.T, conversation *interactiveSession) string {
	t.Helper()

	rows := conversation.screen()
	banner := slices.IndexFunc(rows, func(row string) bool { return strings.Contains(row, readyBanner) })
	if banner < 0 {
		t.Fatalf("no banner on the screen, which shows:\n%s", strings.Join(rows, "\n"))
	}

	return strings.Join(append(slices.Clone(rows[:banner]), "<banner>"), "\n") + "\n"
}

func TestGoldenExecutableCompletionReadsTheConfiguredTools(t *testing.T) {
	compareWithGolden(t, "completion-sources", ".txt", map[string]func() string{
		"built-in tools without a custom declaration": func() string {
			run := newStartupRun(t, "")
			return run.run(t, "--complete", "tool", "re") + run.run(t, "--complete", "tool", "we")
		},
		"a declared tool and its capability group": func() string {
			run := newStartupRun(t, "[tool.weather]\ndescription = \"report the weather\"\ncommand = [\"true\"]\ngroup = \"a\"\n")
			return run.run(t, "--complete", "tool", "we") + run.run(t, "--complete", "caps", "rxwngl")
		},
		"invalid config keeps the built-in tools": func() string {
			run := newStartupRun(t, "[tool.weather]\ngroup = 5\n")
			return run.run(t, "--complete", "tool", "re") + run.run(t, "--complete", "tool", "we")
		},
		"settings before the request apply to it": func() string {
			run := newStartupRun(t, "[tool.weather]\ndescription = \"report the weather\"\ncommand = [\"true\"]\n")
			return run.run(t, "--set", "tool.weather.enabled=false", "--complete", "tool", "we") +
				run.run(t, "-s", "tool.weather.enabled=true", "--complete", "tool", "we")
		},
		"setting keys from the configured tools": func() string {
			run := newStartupRun(t, "[tool.weather]\ndescription = \"report the weather\"\ncommand = [\"true\"]\n")
			return run.run(t, "--complete", "setting") +
				run.run(t, "--complete", "setting", "tool.") +
				run.run(t, "--complete", "setting", "tool.weather.") +
				run.run(t, "--complete", "setting", "tool.weather.enabled=") +
				run.run(t, "--complete", "setting", "grants.re")
		},
	})
}

func TestSettingsBeforeEveryModeAreAccepted(t *testing.T) {
	run := newStartupRun(t, "")
	for _, arguments := range [][]string{
		{"--ctl", "sessions"},
		{"--ctl", "--complete", "command", "se"},
		{"--complete", "option", "--ver"},
		{"--list"},
		{"-lI"},
		{"--usage"},
		{"-U"},
		{"--version"},
	} {
		want := run.run(t, arguments...)
		for _, settings := range [][]string{
			{"-s", "ui.currency=GBP"},
			{"--set", "ui.currency=GBP"},
			{"--set=ui.currency=GBP"},
			{"-sui.currency=GBP", "--set", "agent.model=fake"},
		} {
			got := run.run(t, append(slices.Clone(settings), arguments...)...)
			got = strings.Replace(got, strings.Join(settings, " ")+" ", "", 1)
			if got != want {
				t.Errorf("with %v:\n--- got ---\n%s--- want ---\n%s", settings, got, want)
			}
		}
	}
}

func writeReadableJournal(t *testing.T, directory string, name string, message string) {
	t.Helper()

	started := time.Now().UTC()
	var journal []byte
	for _, line := range []session.Line{
		{Kind: session.Head, Time: started, Version: session.JournalFormat, ID: name, Name: name},
		{Kind: session.Event, Time: started, Event: &agent.Event{Kind: agent.UserMessageEvent, Text: message}},
	} {
		encoded, err := json.Marshal(line)
		if err != nil {
			t.Fatal(err)
		}
		journal = append(append(journal, encoded...), '\n')
	}
	if err := os.WriteFile(filepath.Join(session.Dir(directory, name), "session.jsonl"), journal, 0o600); err != nil {
		t.Fatal(err)
	}
}

const (
	spendBar = `
[bar.top]
left = [{ segment = "session-spend" }]
center = []
right = []

[bar.bottom]
left = []
center = []
right = []
`
	emptyBar = `
[bar.top]
left = []
center = []
right = []

[bar.bottom]
left = []
center = []
right = []
`
)

func TestGoldenAFailedRateRefreshKeepsTheCachedCurrency(t *testing.T) {
	compareWithGolden(t, "rate-refresh", ".txt", map[string]func() string{
		"no cached rate": func() string {
			t.Setenv(location.StateDirVariable, t.TempDir())
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			var notice strings.Builder
			currency := ensureCurrency(ctx, &notice, "GBP", false)
			return notice.String() + "spend: " + currency.Format(2) + "\n"
		},
		"stale cached rate": func() string {
			directory := t.TempDir()
			t.Setenv(location.StateDirVariable, directory)
			body := fmt.Sprintf(`{"version":1,"fetched":%q,"base":"USD","rates":{"GBP":0.5}}`, time.Now().Add(-48*time.Hour).Format(time.RFC3339))
			path := location.GetExchangeRateCachePath()
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			var notice strings.Builder
			currency := ensureCurrency(ctx, &notice, "GBP", false)
			return notice.String() + "spend: " + currency.Format(2) + "\n"
		},
	})
}

const (
	graphicsProbe  = "\x1b_Gi=1,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\"
	graphicsAnswer = "\x1b_Gi=1;OK\x1b\\\x1b[?62;4c"
)

func answerGraphicsProbes(session *interactiveSession, reply string) {
	go func() {
		for asked := 1; session.WaitForCount(graphicsProbe, asked, interactiveDeadline); asked++ {
			if _, err := session.typing.WriteString(reply); err != nil {
				return
			}
		}
	}()
}

const renderImagePreviewConfig = "\n[experimental]\nrender_image_previews = true\n"

func TestGoldenAPictureIsDrawnOnlyWhereTheTerminalSaidItCould(t *testing.T) {
	picture, err := os.ReadFile(filepath.Join(
		"testdata", "input", "pictures", "9e0f33117e1831a53359e08b58884030cc8df3582cd71fffbe3fd794b1f355bb-w800.png",
	))
	if err != nil {
		t.Fatal(err)
	}

	screenPasses := map[string]func() string{}
	capture := func(name string, session *interactiveSession) {
		screen := wrappedBanner.ReplaceAllString(strings.Join(session.screen(), "\n"), "Agent <banner>")
		screenPasses[name] = func() string {
			return fmt.Sprintf("graphics probes: %d\n%s", session.Count(graphicsProbe), screen)
		}
	}
	pictureScreen := func(name string, isAnswering bool, hasOptedIn bool) string {
		rig, endpoint := newEndpointRig(t, sim.New(&sim.Scenario{Model: "fake", Turns: []sim.Turn{
			{Calls: []sim.Call{{Name: "read", Arguments: `{"path":"picture.png"}`}}},
			{Say: "Seen it."},
		}}))
		if err := os.WriteFile(filepath.Join(rig.workspace, "picture.png"), picture, 0o600); err != nil { //nolint:gosec // the test's own workspace
			t.Fatal(err)
		}
		body := emptyBar
		if hasOptedIn {
			body += renderImagePreviewConfig
		}
		writeRigConfig(t, rig, body)
		if isAnswering {
			rig.graphicsReply = graphicsAnswer
		}

		session := rig.start("--yolo", "-m", "opencode-go/fake")
		session.waitFor(readyBanner)
		session.typeText("look at the picture" + pressEnter)
		session.waitFor("Seen it.")
		session.waitToSettle()
		requirePictureReachedModel(t, endpoint.Requests(), picture)
		capture(name, session)
		asked := session.Count(graphicsProbe)
		transmissions := regexp.MustCompile(`\x1b_Ga=T,[^\x1b]*\x1b\\`).FindAllString(session.String(), -1)
		var protocol strings.Builder
		fmt.Fprintf(&protocol, "graphics probes: %d\ntransmissions: %d\n", asked, len(transmissions))
		for _, transmission := range transmissions {
			header, payload, isFound := strings.Cut(strings.TrimSuffix(strings.TrimPrefix(transmission, "\x1b_G"), "\x1b\\"), ";")
			if !isFound || !strings.Contains(header, "f=100,t=f,") {
				t.Fatalf("picture was not transmitted by file as PNG: %q", header)
			}
			path, err := base64.StdEncoding.DecodeString(payload)
			if err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256(picture)
			wantName := fmt.Sprintf("%x-w%d.png", digest, pictures.DisplayWidth)
			if filepath.Base(string(path)) != wantName || filepath.Base(filepath.Dir(string(path))) != "images" {
				t.Fatalf("transmitted %q instead of the stored picture", path)
			}
			stored, err := os.ReadFile(string(path))
			if err != nil {
				t.Fatal(err)
			}
			image, err := png.DecodeConfig(bytes.NewReader(stored))
			if err != nil || image.Width <= 0 || image.Height <= 0 {
				t.Fatalf("transmitted picture is not a valid PNG: %v", err)
			}
			fmt.Fprintf(&protocol, "format: png file\nimage: %dx%d\n", image.Width, image.Height)
		}
		if isAnswering && !hasOptedIn {
			requirePreviewWaitsForRestart(t, rig, session, capture)
		} else {
			session.quit()
		}

		return protocol.String()
	}

	protocolPasses := map[string]func() string{}
	for _, test := range []struct {
		name        string
		isAnswering bool
		hasOptedIn  bool
	}{
		{name: "a terminal that answers the graphics probe", isAnswering: true, hasOptedIn: true},
		{name: "a terminal that ignores the graphics probe", hasOptedIn: true},
		{name: "previews off by default", isAnswering: true},
		{name: "previews off by default without graphics"},
	} {
		protocol := pictureScreen(test.name, test.isAnswering, test.hasOptedIn)
		protocolPasses[test.name] = func() string { return protocol }
	}
	compareWithGolden(t, "picture-detection", ".screen", screenPasses)
	compareWithGolden(t, "picture-detection", ".txt", protocolPasses)
}

func requirePreviewWaitsForRestart(
	t *testing.T, rig *interactiveRig, session *interactiveSession, capture func(string, *interactiveSession),
) {
	t.Helper()

	writeRigConfig(t, rig, emptyBar+renderImagePreviewConfig+compactViewsConfig)
	session.waitFor(tr.NextRunReach + ": experimental.render_image_previews")
	session.typeAndSettle("\f")
	if session.Count(picturePlaceholder) > 0 {
		t.Error("the preview appeared before restarting")
	}
	session.quit()

	stored := rig.storedSessions()
	if len(stored) != 1 {
		t.Fatalf("got %d stored sessions, want one to resume", len(stored))
	}
	resumed := rig.start("--yolo", "-r", stored[0].Name)
	resumed.waitFor(picturePlaceholder)
	capture("resumed with previews on", resumed)

	resumed.typeAndSettle(kittyControlComma)
	resumed.requireHidden("read picture.png")
	resumed.requireHidden(picturePlaceholder)
	resumed.requireShown("Seen it.")
	capture("resumed with previews on, compact view", resumed)

	resumed.typeAndSettle(kittyControlComma)
	resumed.requireShown("read picture.png")
	resumed.requireShown(picturePlaceholder)
	capture("resumed with previews on, full view", resumed)

	writeRigConfig(t, rig, emptyBar+"\n[experimental]\nrender_image_previews = false\n")
	resumed.waitFor(tr.NextRunReach + ": experimental.render_image_previews")
	resumed.typeAndSettle("\f")
	resumed.requireShown(picturePlaceholder)
	resumed.quit()

	disabled := rig.start("--yolo", "-r", stored[0].Name)
	disabled.waitFor("Seen it.")
	disabled.requireShown("read picture.png")
	disabled.requireHidden(picturePlaceholder)
	capture("resumed with previews turned off", disabled)
	disabled.quit()
}

func requirePictureReachedModel(t *testing.T, requests []sim.Request, picture []byte) {
	t.Helper()

	encoded := base64.StdEncoding.EncodeToString(picture)
	for _, request := range requests {
		for _, entry := range request.Input {
			if strings.Contains(string(entry.Raw), encoded) {
				return
			}
		}
	}
	t.Fatal("the model did not receive the image")
}

func (self *startupRun) sessionTools(t *testing.T) string {
	t.Helper()

	var tools strings.Builder
	for _, stored := range self.rig.storedSessions() {
		fmt.Fprintf(&tools, "session tools: %s\n", strings.Join(stored.Meta.Tools, ", "))
		if availability, isRecorded := toolset.LastRecordedAvailability(stored.Events); isRecorded {
			for _, name := range slices.Sorted(maps.Keys(availability)) {
				fmt.Fprintf(&tools, "  %s: %s\n", name, availability[name])
			}
		}
	}

	return tools.String()
}

func TestGoldenAHeadlessSessionOffersOnlyTheToolsThatWorkAlone(t *testing.T) {
	const everythingElse = "[tool.weather]\ndescription = \"report the weather\"\ncommand = [\"true\"]\npermission = \"allow\"\ngroup = \"a\"\n"
	compareWithGolden(t, "headless-tools", ".txt", map[string]func() string{
		"a headless session beside every other kind of tool": func() string {
			run := newStartupRun(t, everythingElse, "Headless answer.")
			return run.run(t, "-p", "--yolo", "-m", "opencode-go/fake", "-c", "a", "a question") + run.sessionTools(t)
		},
		"a headless session naming its own tools": func() string {
			run := newStartupRun(t, everythingElse, "Narrow answer.")
			return run.run(t, "-p", "--yolo", "-m", "opencode-go/fake", "-t", "read", "-t", "bash", "a question") + run.sessionTools(t)
		},
		"a headless session naming tools that need somebody there": func() string {
			run := newStartupRun(t, everythingElse)
			return run.run(t, "-p", "--yolo", "-m", "opencode-go/fake", "-t", "read", "-t", "task", "-t", "weather", "a question") +
				run.sessionTools(t)
		},
		"an interactive session resumed headless": func() string {
			run := newStartupRun(t, everythingElse, "Interactive answer.", "Resumed answer.")
			session := run.rig.start("--yolo", "-m", "opencode-go/fake", "-c", "a", "a question")
			session.waitFor("Interactive answer.")
			session.quit()
			name := run.onlySessionName(t)
			resumed := run.run(t, "-p", "-r", name, "another question")
			return strings.ReplaceAll(resumed+run.sessionTools(t), name, "<session>")
		},
		"a headless session resumed interactively": func() string {
			run := newStartupRun(t, everythingElse, "Interactive answer.", "Headless answer.", "Interactive again.")
			session := run.rig.start("--yolo", "-m", "opencode-go/fake", "-c", "a", "a question")
			session.waitFor("Interactive answer.")
			session.quit()
			name := run.onlySessionName(t)
			headless := run.run(t, "-p", "-r", name, "another question")
			session = run.rig.start("-r", name, "back at the keyboard")
			session.waitFor("Interactive again.")
			session.requireShown("tool is available again.")
			session.quit()
			return strings.ReplaceAll(headless+run.sessionTools(t), name, "<session>")
		},
	})
}

func TestGoldenACommandLineSettingTurnsOffOneCustomTool(t *testing.T) {
	const twoTools = "[tool.weather]\ndescription = \"report the weather\"\ncommand = [\"true\"]\npermission = \"allow\"\ngranted = true\n\n" +
		"[tool.tide]\ndescription = \"report the tide\"\ncommand = [\"true\"]\npermission = \"allow\"\ngranted = true\n"
	interactiveTools := func(arguments ...string) string {
		run := newStartupRun(t, twoTools, "Tool answer.")
		session := run.rig.start(append([]string{"--yolo", "-m", "opencode-go/fake"}, arguments...)...)
		session.waitFor("Tool answer.")
		session.quit()
		return fmt.Sprintf("$ oh %s\n%s", strings.Join(arguments, " "), run.sessionTools(t))
	}
	compareWithGolden(t, "command-line-tools", ".txt", map[string]func() string{
		"every configured custom tool": func() string {
			return interactiveTools("a question")
		},
		"one custom tool turned off on the command line": func() string {
			return interactiveTools("-s", "tool.tide.enabled=false", "a question")
		},
	})
}
