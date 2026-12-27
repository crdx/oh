package umwelt

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/bar"
	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/internal/app/input"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/pathgrant"
	"crdx.org/oh/internal/app/portgrant"
	"crdx.org/oh/internal/app/record"
	"crdx.org/oh/internal/app/segment"
	"crdx.org/oh/internal/app/segment/markedCount"
	"crdx.org/oh/internal/app/segment/modeToggle"
	"crdx.org/oh/internal/app/sessions"
	"crdx.org/oh/internal/app/stash"
	"crdx.org/oh/internal/app/store"
	"crdx.org/oh/internal/app/taskrecord"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/session"
	"crdx.org/oh/pkg/tasks"
)

const goldenForkSourceName = "able-dolphin"

func storeGoldenForkSource(
	t *testing.T,
	workspaceDir string,
	meta store.Meta,
	drafts []string,
	events ...agent.Event,
) *sessions.ForkSource {
	t.Helper()

	directory := t.TempDir()
	meta.WorkspaceDir = workspaceDir
	log, err := store.Create(directory, meta)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range append([]agent.Event{{Kind: agent.UserMessageEvent, Text: "begin"}}, events...) {
		if err := log.RecordEvent(event); err != nil {
			t.Fatal(err)
		}
	}
	draftStash, err := stash.Open(session.BuildDir(directory, log.GetName()), log.EnsurePersisted)
	if err != nil {
		t.Fatal(err)
	}
	for _, draft := range drafts {
		if _, err := draftStash.Push(draft); err != nil {
			t.Fatal(err)
		}
	}
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}

	renamed := session.BuildDir(directory, goldenForkSourceName)
	if err := os.Rename(session.BuildDir(directory, log.GetName()), renamed); err != nil {
		t.Fatal(err)
	}
	metaPath := filepath.Join(renamed, "meta.json")
	encoded, err := os.ReadFile(metaPath) //nolint:gosec // a session the test created
	if err != nil {
		t.Fatal(err)
	}
	var sessionMeta session.Meta
	if err := json.Unmarshal(encoded, &sessionMeta); err != nil {
		t.Fatal(err)
	}
	sessionMeta.Name = goldenForkSourceName
	if encoded, err = json.Marshal(sessionMeta); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(metaPath, encoded, 0o600); err != nil {
		t.Fatal(err)
	}

	forkSource, err := sessions.GetForkSource(directory, work.At(workspaceDir), goldenForkSourceName, "")
	if err != nil {
		t.Fatal(err)
	}

	return forkSource
}

type forkGoldenPaths struct {
	reference string
	missing   string
	moved     string
}

type forkGoldenSource struct {
	events           func(paths forkGoldenPaths) []agent.Event
	drafts           []string
	hasCorruptStash  bool
	isOutsideSandbox bool
	refusesPorts     bool
	isHeadless       bool
}

type forkGoldenDrawing struct {
	screen string
	told   string
}

func forkGoldenTasks() agent.Event {
	return taskrecord.BuildListingEvent([]tasks.Snapshot{
		{ID: "task-1", ToolName: "bash", Run: 2, State: tasks.Running, IsRespawning: true, Output: "previous run"},
		{ID: "task-2", ToolName: "bash", Run: 1, State: tasks.Queued},
		{ID: "task-3", ToolName: "bash", Run: 1, State: tasks.Done, Output: "build complete"},
	})
}

func forkGoldenGrant(t *testing.T, path string, access pathgrant.Access) agent.Event {
	t.Helper()

	event, err := pathgrant.BuildChangeEvent(path, []pathgrant.Grant{{Path: path, Access: access}})
	if err != nil {
		t.Fatal(err)
	}

	return event
}

func forkGoldenForward(t *testing.T, routes ...portgrant.Route) agent.Event {
	t.Helper()

	event, err := portgrant.BuildForwardChangeEvent("127.1.2.3", routes[len(routes)-1].Port, routes)
	if err != nil {
		t.Fatal(err)
	}

	return event
}

func drawForkGolden(t *testing.T, source forkGoldenSource) forkGoldenDrawing {
	t.Helper()

	paths := forkGoldenPaths{
		reference: stableGoldenGrantPath(t, "reference", true),
		missing:   stableGoldenGrantPath(t, "missing", false),
		moved:     stableGoldenGrantPath(t, "moved", false),
	}
	if err := os.Symlink(paths.reference, paths.moved); err != nil {
		t.Fatal(err)
	}

	var screenOutput bytes.Buffer
	self := testConversation(t, &screenOutput)
	self.screen = output.NewTerminalOfSize(&screenOutput, replayColumns, replayLines)
	provider := &messageCaptureProvider{}
	self.agent = agent.New("", provider, nil)
	sessionsDir := t.TempDir()
	log, err := store.CreateNamed(sessionsDir, goldenSessionName, store.Meta{})
	if err != nil {
		t.Fatal(err)
	}
	self.recorder = record.New(log)
	self.draftStash, err = stash.Open(session.BuildDir(sessionsDir, log.GetName()), log.EnsurePersisted)
	if err != nil {
		t.Fatal(err)
	}

	workspaceDir := t.TempDir()
	preparePathGrantCommands(t, self, openTestWorkspace(t, workspaceDir))
	forwarder := portgrant.Forwarder{}
	if !source.isOutsideSandbox {
		forwarder = portgrant.Forwarder{
			Forward: func(uint16) error {
				if source.refusesPorts {
					return errors.New("address already in use")
				}
				return nil
			},
			Revoke: func(uint16) error { return nil },
		}
	}
	if !source.isHeadless {
		self.tasks = tasks.New(t.Context())
		t.Cleanup(self.tasks.Close)
	}
	self.forwards = portgrant.NewForwards(forwarder, "127.9.9.9")

	forkSource := storeGoldenForkSource(t, workspaceDir, store.Meta{}, source.drafts, source.events(paths)...)
	if source.hasCorruptStash {
		if err := os.WriteFile(filepath.Join(filepath.Dir(forkSource.SourceChatPath), stash.FileName), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	self.carryOver(forkSource)
	self.start(forkSource.GetInitialUserMessage(forkSource.DroppedChatName))
	self.waitForCurrentTurn()
	if sourceTasks, wasRecorded := taskrecord.FindLastRecorded(forkSource.GetEvents()); wasRecorded {
		carried, _ := taskrecord.FindLastRecorded(self.recordedEvents)
		for _, snapshot := range carried {
			if snapshot.State.IsLive() || snapshot.IsRespawning {
				t.Errorf("fork kept a task live: %+v", snapshot)
			}
			index := slices.IndexFunc(sourceTasks, func(source tasks.Snapshot) bool { return source.ID == snapshot.ID })
			if index < 0 || sourceTasks[index].State == tasks.Done || snapshot.Output != sourceTasks[index].Output {
				t.Errorf("fork carried a task it should not, or changed its output: %+v", snapshot)
			}
		}
	}

	drawn := screenOutput.String()
	var replayOutput bytes.Buffer
	replayUmwelt := &App{
		agent:          self.agent,
		screen:         output.NewTerminalOfSize(&replayOutput, replayColumns, replayLines),
		recordedEvents: self.recordedEvents,
	}
	replayUmwelt.replay()
	requireSameVisibleScreen(t, "a fork's opening differs from its replay", drawn, replayOutput.String())

	inputLine := edit.NewInput(nil)
	self.inputLine = inputLine
	if len(source.drafts) > 0 {
		layout, err := configFrom(t, "").BuildLayout(availableSegments(work.At(workspaceMarker), self))
		if err != nil {
			t.Fatal(err)
		}
		self.display.bar = bar.NewConfiguration(nil, layout)
	}
	self.show(inputLine)

	sessionName := log.GetName()
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	transcript, err := os.ReadFile(filepath.Join(sessionsDir, sessionName, "chat.md")) //nolint:gosec // the test's own session
	if err != nil {
		t.Fatal(err)
	}

	carriedTasks := "none"
	if carried, _ := taskrecord.FindLastRecorded(self.recordedEvents); len(carried) > 0 {
		var carriedLines []string
		for _, snapshot := range carried {
			carriedLines = append(carriedLines, snapshot.ID+" "+string(snapshot.State))
		}
		carriedTasks = strings.Join(carriedLines, "\n")
	}
	told := "--- told the model ---\n" + strings.Join(provider.messages, "\n---\n") +
		"\n--- carried tasks ---\n" + carriedTasks +
		"\n--- chat.md ---\n" + canonicalSessionTranscript(string(transcript), sessionName)

	stable := func(text string) string {
		text = stableGoldenGrantText(text, filepath.Dir(paths.reference))
		return strings.ReplaceAll(text, goldenProcessIdentity(), stableProcessIdentity)
	}

	return forkGoldenDrawing{screen: stable(screenOutput.String()), told: stable(told)}
}

func TestGoldenAForkCarriesItsSourceOver(t *testing.T) {
	sources := map[string]forkGoldenSource{
		"a source holding nothing to carry": {
			events: func(forkGoldenPaths) []agent.Event { return nil },
		},
		"stashed drafts carried over": {
			drafts: []string{"check the docs", "run the tests"},
			events: func(forkGoldenPaths) []agent.Event { return nil },
		},
		"an unreadable stash left behind": {
			hasCorruptStash: true,
			events:          func(forkGoldenPaths) []agent.Event { return nil },
		},
		"a grant carried over": {
			events: func(paths forkGoldenPaths) []agent.Event {
				return []agent.Event{forkGoldenGrant(t, paths.reference, pathgrant.ReadAccess|pathgrant.WriteAccess)}
			},
		},
		"a grant that no longer resolves": {
			events: func(paths forkGoldenPaths) []agent.Event {
				return []agent.Event{forkGoldenGrant(t, paths.missing, pathgrant.ReadAccess)}
			},
		},
		"a grant whose path became a symbolic link": {
			events: func(paths forkGoldenPaths) []agent.Event {
				return []agent.Event{forkGoldenGrant(t, paths.moved, pathgrant.ReadAccess|pathgrant.WriteAccess)}
			},
		},
		"a grant revoked in the source": {
			events: func(paths forkGoldenPaths) []agent.Event {
				revoked, err := pathgrant.BuildChangeEvent(paths.reference, nil)
				if err != nil {
					t.Fatal(err)
				}
				return []agent.Event{forkGoldenGrant(t, paths.reference, pathgrant.ReadAccess), revoked}
			},
		},
		"a forward carried over": {
			events: func(forkGoldenPaths) []agent.Event {
				return []agent.Event{forkGoldenForward(t, portgrant.Route{Port: 8080})}
			},
		},
		"a forward that cannot be opened again": {
			refusesPorts: true,
			events: func(forkGoldenPaths) []agent.Event {
				return []agent.Event{forkGoldenForward(t, portgrant.Route{Port: 8080})}
			},
		},
		"running tasks carried over": {
			events: func(forkGoldenPaths) []agent.Event {
				return []agent.Event{forkGoldenTasks()}
			},
		},
		"tasks stopped when the source session closed": {
			events: func(forkGoldenPaths) []agent.Event {
				stopped := tasks.Snapshot{ID: "task-1", ToolName: "bash", Run: 1, State: tasks.Stopped, Failure: "the task supervisor is closed"}
				return []agent.Event{
					taskrecord.BuildFinishedEvent(tasks.Conclusion{Snapshot: stopped, IsFinal: true, IsSilent: true, IsSessionEnded: true}),
					taskrecord.BuildListingEvent([]tasks.Snapshot{stopped}),
				}
			},
		},
		"tasks carried into a headless fork": {
			isHeadless: true,
			events: func(forkGoldenPaths) []agent.Event {
				return []agent.Event{forkGoldenTasks()}
			},
		},
		"tasks stopped by the close carried beside finished ones left behind": {
			events: func(forkGoldenPaths) []agent.Event {
				stopped := tasks.Snapshot{ID: "dev", ToolName: "bash", Run: 1, State: tasks.Stopped, Failure: "the task supervisor is closed"}
				finished := tasks.Snapshot{ID: "bash-7", ToolName: "bash", Run: 1, State: tasks.Done, Output: "build complete"}
				failed := tasks.Snapshot{ID: "bash-8", ToolName: "bash", Run: 1, State: tasks.Failed, Failure: "exit status 1"}
				return []agent.Event{
					taskrecord.BuildFinishedEvent(tasks.Conclusion{Snapshot: finished, IsFinal: true}),
					taskrecord.BuildEndedEvent(tasks.Conclusion{Snapshot: finished, IsFinal: true}),
					taskrecord.BuildFinishedEvent(tasks.Conclusion{Snapshot: stopped, IsFinal: true, IsSilent: true, IsSessionEnded: true}),
					taskrecord.BuildListingEvent([]tasks.Snapshot{finished, failed, stopped}),
				}
			},
		},
		"finished tasks left behind": {
			events: func(forkGoldenPaths) []agent.Event {
				return []agent.Event{taskrecord.BuildListingEvent([]tasks.Snapshot{
					{ID: "task-3", ToolName: "bash", Run: 1, State: tasks.Done, Output: "build complete"},
				})}
			},
		},
		"a discarded task completion left behind": {
			events: func(forkGoldenPaths) []agent.Event {
				discarded := tasks.Snapshot{ID: "task-3", ToolName: "bash", Run: 1, State: tasks.Done, Output: "discarded completion must stay hidden"}
				retained := tasks.Snapshot{ID: "task-4", ToolName: "bash", Run: 1, State: tasks.Done, Output: "retained completion is announced"}
				return []agent.Event{
					taskrecord.BuildFinishedEvent(tasks.Conclusion{Snapshot: discarded, IsFinal: true}),
					taskrecord.BuildFinishedEvent(tasks.Conclusion{Snapshot: retained, IsFinal: true}),
					taskrecord.BuildListingEvent([]tasks.Snapshot{discarded, retained}),
					taskrecord.BuildListingEvent([]tasks.Snapshot{retained}),
				}
			},
		},
		"everything carried over at once": {
			events: func(paths forkGoldenPaths) []agent.Event {
				return []agent.Event{
					forkGoldenGrant(t, paths.reference, pathgrant.ReadAccess),
					forkGoldenForward(t, portgrant.Route{Port: 3000}, portgrant.Route{Port: 8080, TaskName: "task-1"}),
					forkGoldenTasks(),
				}
			},
		},
		"a sandboxed source forked outside the sandbox": {
			isOutsideSandbox: true,
			events: func(paths forkGoldenPaths) []agent.Event {
				return []agent.Event{
					forkGoldenGrant(t, paths.reference, pathgrant.ReadAccess),
					forkGoldenForward(t, portgrant.Route{Port: 8080, TaskName: "task-1"}),
					forkGoldenTasks(),
				}
			},
		},
	}

	screens := map[string]func() string{}
	told := map[string]func() string{}
	for name, source := range sources {
		screens[name] = func() string { return drawForkGolden(t, source).screen }
		told[name] = func() string { return drawForkGolden(t, source).told }
	}

	compareWithGolden(t, "fork-carry-over", ".ansi", screens)
	compareWithGolden(t, "fork-carry-over", ".screen", showPasses(t, screens))
	compareWithGolden(t, "fork-carry-over", ".txt", told)
}

func TestGoldenAForkDrawsItsSourcesModeAndConfinement(t *testing.T) {
	modeOf := func(isChosen bool) func() string {
		return func() string {
			recordedCaps := caps.Read | caps.Shell | caps.Git
			forkSource := storeGoldenForkSource(t, t.TempDir(), store.Meta{}, nil, caps.BuildModeEvent(recordedCaps))
			forkedCaps, _ := sessions.ResolveForkedCaps(caps.Read|caps.Shell|caps.Write, "", isChosen, "", forkSource)

			forkedUmwelt := &App{mode: caps.NewMode(forkedCaps)}
			modeSegment, err := modeToggle.New(forkedUmwelt.getGrantedCaps, forkedUmwelt.isPrefixPending)(nil)
			if err != nil {
				t.Fatal(err)
			}

			return modeSegment.Render(segment.Context{})
		}
	}
	rulesOf := func(isSourceYolo bool, isYoloChosen bool, drafts []string) func() string {
		return func() string {
			forkSource := storeGoldenForkSource(t, t.TempDir(), store.Meta{Yolo: isSourceYolo}, drafts)
			forkedUmwelt := &App{runMode: runMode{isYolo: sessions.ResolveForkedConfinement(isYoloChosen, forkSource)}}
			forkedUmwelt.carryOver(forkSource)
			stashSegment, err := markedCount.New("🗃️", forkedUmwelt.countStash)(nil)
			if err != nil {
				t.Fatal(err)
			}
			block := input.Block{
				Top:    input.Ruler{Left: "oh"},
				Input:  edit.Frame{Rows: []string{"> carry on"}},
				Bottom: input.Ruler{Left: stashSegment.Render(segment.Context{}), Right: "rxw ngl"},
				Rule:   forkedUmwelt.chooseRuleStyle(),
			}
			rows, _, _ := block.RenderRows(narrowColumns)

			return strings.Join(rows, "\n")
		}
	}

	compareWithGolden(t, "fork-mode", ".ansi", map[string]func() string{
		"source left in rxg, forked without -c":               modeOf(false),
		"source left in rxg, forked with -c rxw":              modeOf(true),
		"sandboxed source, forked without the flag":           rulesOf(false, false, nil),
		"sandboxed source, forked with the flag":              rulesOf(false, true, nil),
		"source outside the sandbox, forked without flag":     rulesOf(true, false, nil),
		"sandboxed source with a stash, forked with the flag": rulesOf(false, true, []string{"review the diffs"}),
	})
}
