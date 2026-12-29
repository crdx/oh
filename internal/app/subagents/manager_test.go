package subagents

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/metrics"
	"crdx.org/oh/internal/app/model"
	"crdx.org/oh/internal/app/record"
	"crdx.org/oh/internal/app/store"
	"crdx.org/oh/internal/app/subagentrecord"
	"crdx.org/oh/internal/app/toolset"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/session"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/toolbox/messageparent"
	"crdx.org/oh/pkg/toolbox/subagent"
)

const parentName = "frugal-ladybird"

type answeringProvider struct {
	prompts []string
}

func (self *answeringProvider) Configure(string, []tool.Definition) {}
func (self *answeringProvider) AddUserMessage(message string) {
	self.prompts = append(self.prompts, message)
}
func (self *answeringProvider) AddToolResults([]agent.ToolCallResult) {}

func (self *answeringProvider) Dump() []json.RawMessage {
	items := make([]json.RawMessage, len(self.prompts))
	for index, prompt := range self.prompts {
		items[index] = json.RawMessage(strconv.Quote(prompt))
	}
	return items
}

func (self *answeringProvider) Load(items []json.RawMessage) {
	self.prompts = nil
	for _, item := range items {
		var prompt string
		if json.Unmarshal(item, &prompt) == nil {
			self.prompts = append(self.prompts, prompt)
		}
	}
}

func (self *answeringProvider) Send(ctx context.Context, yield agent.Yield) (agent.Reply, error) {
	if err := ctx.Err(); err != nil {
		return agent.Reply{}, err
	}
	answer := strings.Join(self.prompts, " then ")
	yield(agent.Output{Kind: agent.ModelMessageEvent, Text: answer, Done: false})
	yield(agent.Output{
		Kind: agent.ModelMessageEvent,
		Done: true,
		Usage: &agent.Usage{
			InputTokens:  100,
			OutputTokens: 10,
			Cache:        &agent.CacheUsage{},
		},
	})
	return agent.Reply{}, nil
}

type toolUsingProvider struct {
	wasAnswered bool
	result      string
}

func (self *toolUsingProvider) Configure(string, []tool.Definition) {}
func (self *toolUsingProvider) AddUserMessage(string)               {}
func (self *toolUsingProvider) AddToolResults(results []agent.ToolCallResult) {
	self.result = results[0].Output
}

func (self *toolUsingProvider) Send(_ context.Context, yield agent.Yield) (agent.Reply, error) {
	if !self.wasAnswered {
		self.wasAnswered = true
		yield(agent.Output{Kind: agent.ModelReasoningEvent, Text: "I will use a tool."})
		yield(agent.Output{Kind: agent.ModelReasoningEvent, Done: true})
		return agent.Reply{Calls: []agent.ToolCall{{ID: "probe-1", Name: "probe", Arguments: `{}`}}}, nil
	}
	yield(agent.Output{Kind: agent.ModelMessageEvent, Text: self.result})
	yield(agent.Output{Kind: agent.ModelMessageEvent, Done: true})
	return agent.Reply{}, nil
}

type waitingProvider struct{}

func (waitingProvider) Configure(string, []tool.Definition)   {}
func (waitingProvider) AddUserMessage(string)                 {}
func (waitingProvider) AddToolResults([]agent.ToolCallResult) {}
func (waitingProvider) Send(ctx context.Context, _ agent.Yield) (agent.Reply, error) {
	<-ctx.Done()
	return agent.Reply{}, ctx.Err()
}

type testFamily struct {
	directory   string
	scratch     string
	workspace   string
	caps        *caps.Set
	concurrency int
	revalidate  func(string) error
}

func newTestFamily(t *testing.T) testFamily {
	t.Helper()
	root := t.TempDir()
	family := testFamily{
		directory: session.BuildChildrenDir(filepath.Join(root, "sessions"), parentName),
		scratch:   filepath.Join(root, "farm", parentName),
		workspace: filepath.Join(root, "workspace"),
		caps:      new(caps.Set),
	}
	*family.caps = caps.Read | caps.Shell
	for _, directory := range []string{family.scratch, family.workspace} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return family
}

func (self testFamily) manager(t *testing.T, factory Factory) *Manager {
	t.Helper()
	choice := model.Choice{Provider: "anthropic", ID: "claude-opus-5"}
	manager, err := New(Options{
		Directory: self.directory,
		Scratch:   self.scratch,
		Parent:    parentName,
		Models:    []ChildModel{{Choice: choice, Selection: model.Selection{Provider: "anthropic", Model: "claude-opus-5"}}},
		Factory:   factory,
		PickName:  func(int) int { return 0 },
		Workspace: func(directory string) (string, error) {
			switch directory {
			case "":
				return self.workspace, nil
			case "/unreadable":
				return "", errors.New("/unreadable is not a directory you can read")
			}
			return directory, nil
		},
		RevalidateWorkspace: self.revalidate,
		Caps:                func() caps.Set { return *self.caps },
		Concurrency:         self.concurrency,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Close)
	return manager
}

func answering(provider func() agent.Provider) Factory {
	return func(_ context.Context, child Child) (Worker, error) {
		prompt := child.SystemPrompt
		if prompt == "" {
			prompt = "child of " + parentName + " in " + child.Workspace
		}
		return Worker{Agent: agent.New(prompt, provider(), nil), SystemPrompt: prompt, Close: func() {}}, nil
	}
}

func waiting() Factory {
	return answering(func() agent.Provider { return waitingProvider{} })
}

func untilSettled(t *testing.T, manager *Manager, name string) {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	for slices.ContainsFunc(manager.ListSnapshots(), func(snapshot Snapshot) bool {
		return snapshot.Name == name && snapshot.State.IsLive()
	}) {
		if time.Now().After(deadline) {
			t.Fatalf("%s never settled", name)
		}
		time.Sleep(time.Millisecond)
	}
}

func untilFinished(t *testing.T, manager *Manager, count int) []agent.Event {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var events []agent.Event
	for finished := 0; finished < count; {
		select {
		case event := <-manager.GetEvents():
			events = append(events, event)
			if event.Kind == subagentrecord.Finished {
				finished++
			}
		case <-ctx.Done():
			t.Fatalf("only %d of %d children finished", finished, count)
		}
	}
	return events
}

func TestTheConcurrencySettingCapsHowManyChildrenRunAtOnce(t *testing.T) {
	family := newTestFamily(t)
	family.concurrency = 2
	manager := family.manager(t, waiting())
	tasks := func(count int) []subagent.Task {
		return slices.Repeat([]subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "wait"}}, count)
	}
	if manager.GetConcurrency() != 2 {
		t.Errorf("got concurrency %d, want 2", manager.GetConcurrency())
	}
	if _, err := manager.Start(t.Context(), "", tasks(3)); err == nil || !strings.Contains(err.Error(), "at most 2") {
		t.Fatalf("three children were started under a limit of two: %v", err)
	}
	if _, err := manager.Start(t.Context(), "", tasks(2)); err != nil {
		t.Fatalf("two children were refused under a limit of two: %v", err)
	}
	if _, err := manager.Start(t.Context(), "", tasks(1)); err == nil || !strings.Contains(err.Error(), "at most 2") {
		t.Fatalf("a third running child was started: %v", err)
	}
}

func TestAtMostFiveChildrenRunAtOnceAcrossCalls(t *testing.T) {
	manager := newTestFamily(t).manager(t, waiting())
	tasks := func(count int) []subagent.Task {
		return slices.Repeat([]subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "wait"}}, count)
	}
	if _, err := manager.Start(t.Context(), "", tasks(6)); err == nil || !strings.Contains(err.Error(), "at most 5") {
		t.Fatalf("six children in one call were started: %v", err)
	}
	if _, err := manager.Start(t.Context(), "", tasks(3)); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Start(t.Context(), "", tasks(2)); err != nil {
		t.Fatalf("a second batch within the limit was refused: %v", err)
	}
	if _, err := manager.Start(t.Context(), "", tasks(1)); err == nil || !strings.Contains(err.Error(), "at most 5") {
		t.Fatalf("a sixth running child was started: %v", err)
	}
	if got := len(manager.ListSnapshots()); got != 5 {
		t.Errorf("got %d children, want 5", got)
	}
}

func TestChildrenShareTheParentsAdjectiveAndNotItsEmoji(t *testing.T) {
	manager := newTestFamily(t).manager(t, waiting())
	if _, err := manager.Start(t.Context(), "", slices.Repeat([]subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "wait"}}, 3)); err != nil {
		t.Fatal(err)
	}
	emojis := []string{session.GetEmoji(parentName)}
	for _, snapshot := range manager.ListSnapshots() {
		if !strings.HasPrefix(snapshot.Name, "frugal-") {
			t.Errorf("%s does not share its parent's adjective", snapshot.Name)
		}
		if slices.Contains(emojis, session.GetEmoji(snapshot.Name)) {
			t.Errorf("%s repeats an emoji already in its family", snapshot.Name)
		}
		emojis = append(emojis, session.GetEmoji(snapshot.Name))
	}
}

func TestRevokingShellStopsOnlyLiveChildren(t *testing.T) {
	manager := newTestFamily(t).manager(t, waiting())
	if _, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "first"}, {Model: "anthropic/claude-opus-5", Prompt: "second"}}); err != nil {
		t.Fatal(err)
	}
	names := manager.StopLosing(caps.Shell)
	if len(names) != 2 {
		t.Fatalf("stopped names %v", names)
	}
	if again := manager.StopLosing(caps.Shell); len(again) != 0 {
		t.Fatalf("stopped them again: %v", again)
	}
	for _, name := range names {
		untilSettled(t, manager, name)
	}
	for _, snapshot := range manager.ListSnapshots() {
		if snapshot.State != subagentrecord.Stopped {
			t.Errorf("%s remains %s", snapshot.Name, snapshot.State)
		}
	}
	notice, isNoticed := subagentrecord.FormatAccessWithdrawnStopNotice(subagentrecord.BuildAccessWithdrawnStopEvent(names, caps.Shell))
	if !isNoticed || !strings.Contains(notice, strings.Join(names, ", ")) {
		t.Errorf("missing access withdrawal notice %q", notice)
	}
}

func TestAChildRecordsItsConversationInItsOwnJournal(t *testing.T) {
	family := newTestFamily(t)
	probe := tool.Implement(
		tool.Definition{Name: "probe", Description: "probe", Schema: tool.Schema{}},
		func(struct{}) tool.CallRendering { return tool.CallRendering{Subject: "probe"} },
	).RunPlain(func(context.Context, struct{}) (string, error) { return "verified", nil })
	manager := family.manager(t, func(context.Context, Child) (Worker, error) {
		return Worker{
			Agent:        agent.New("child system", &toolUsingProvider{}, []tool.Tool{probe}),
			Tools:        []tool.Tool{probe},
			SystemPrompt: "child system",
			Close:        func() {},
		}, nil
	})
	if _, err := manager.Start(t.Context(), "shared", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "investigate"}}); err != nil {
		t.Fatal(err)
	}
	events := untilFinished(t, manager, 1)
	var kinds []agent.Kind
	for _, event := range events {
		kinds = append(kinds, event.Kind)
	}
	if !slices.Equal(kinds, []agent.Kind{subagentrecord.Started, subagentrecord.Finished}) {
		t.Fatalf("the parent was handed %v rather than only its facts", kinds)
	}
	if events[1].Text != "verified" || subagentrecord.UsageOf(events[1]) == nil {
		t.Errorf("the finish carries %q and usage %v", events[1].Text, subagentrecord.UsageOf(events[1]))
	}
	name := events[0].Subagent
	stored, err := store.Read(family.directory, name)
	if err != nil {
		t.Fatal(err)
	}
	if stored.ID != events[0].ID {
		t.Errorf("the started fact names session %s, but the child is %s", events[0].ID, stored.ID)
	}
	var childKinds []agent.Kind
	for _, event := range stored.Events {
		childKinds = append(childKinds, event.Kind)
	}
	want := []agent.Kind{caps.ModeChange, agent.UserMessageEvent, agent.ModelReasoningEvent, agent.ToolCallRequestEvent, agent.ToolCallResultEvent, agent.ModelMessageEvent}
	if !slices.Equal(childKinds, want) {
		t.Fatalf("the child journal holds %v, want %v", childKinds, want)
	}
	if stored.Meta.SystemPrompt != "child system" || !slices.Equal(stored.Meta.Tools, []string{"probe"}) {
		t.Errorf("the child froze %q with %v", stored.Meta.SystemPrompt, stored.Meta.Tools)
	}
}

func TestAChildKeepsItsScratchAndItsWorkspaceIsChosenByItsParent(t *testing.T) {
	family := newTestFamily(t)
	prepared := filepath.Join(family.scratch, "job")
	if err := os.Mkdir(prepared, 0o700); err != nil {
		t.Fatal(err)
	}
	var workspaces []string
	var workspacesMutex sync.Mutex
	manager := family.manager(t, func(ctx context.Context, child Child) (Worker, error) {
		workspacesMutex.Lock()
		workspaces = append(workspaces, child.Workspace)
		workspacesMutex.Unlock()
		if err := child.ScratchRoot.WriteFile("work", []byte(child.Name), 0o600); err != nil {
			return Worker{}, err
		}
		return answering(func() agent.Provider { return &answeringProvider{} })(ctx, child)
	})
	if _, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "unread", Workspace: "/unreadable"}}); err == nil {
		t.Fatal("a child started in a directory its parent cannot read")
	}
	if _, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "here"}, {Model: "anthropic/claude-opus-5", Prompt: "there", Workspace: prepared}}); err != nil {
		t.Fatal(err)
	}
	events := untilFinished(t, manager, 2)
	for _, event := range events {
		if event.Kind != subagentrecord.Started {
			continue
		}
		origin, _ := subagentrecord.DecodeOrigin(event)
		want := family.workspace
		if event.Text == "there" {
			want = prepared
		}
		if origin.Workspace != want {
			t.Errorf("%s recorded workspace %s, want %s", event.Subagent, origin.Workspace, want)
		}
		written, err := os.ReadFile(filepath.Join(family.scratch, ScratchName, event.Subagent, "work"))
		if err != nil || string(written) != event.Subagent {
			t.Errorf("%s's scratch was not kept: %q, %v", event.Subagent, written, err)
		}
		stored, err := store.Read(family.directory, event.Subagent)
		if err != nil || stored.Meta.WorkspaceDir != want {
			t.Errorf("%s's session is in %+v, %v", event.Subagent, stored, err)
		}
	}
	workspacesMutex.Lock()
	defer workspacesMutex.Unlock()
	if !slices.Contains(workspaces, prepared) || !slices.Contains(workspaces, family.workspace) {
		t.Errorf("children were opened in %v", workspaces)
	}
}

func TestSendResumesAFinishedChildInItsOwnSession(t *testing.T) {
	family := newTestFamily(t)
	manager := family.manager(t, answering(func() agent.Provider { return &answeringProvider{} }))
	if _, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "first"}}); err != nil {
		t.Fatal(err)
	}
	name := untilFinished(t, manager, 1)[0].Subagent
	untilSettled(t, manager, name)
	if _, err := manager.Send(t.Context(), "frugal-nobody", "hello"); err == nil {
		t.Error("a follow-up reached a child nobody started")
	}
	if _, err := manager.Send(t.Context(), name, "second"); err != nil {
		t.Fatal(err)
	}
	events := untilFinished(t, manager, 1)
	if events[0].Kind != subagentrecord.Sent || events[0].Text != "second" {
		t.Fatalf("the follow-up was recorded as %+v", events[0])
	}
	if failure := events[len(events)-1].Failure; failure != nil {
		t.Fatalf("the follow-up failed: %s", failure.FormatText())
	}
	if answer := events[len(events)-1].Text; answer != "first then second" {
		t.Errorf("the resumed child answered %q without its earlier turn", answer)
	}
	stored, err := store.Read(family.directory, name)
	if err != nil {
		t.Fatal(err)
	}
	if stored.TurnCompletions != 2 {
		t.Errorf("the child journal holds %d turns, want 2", stored.TurnCompletions)
	}
}

func TestAFollowUpIsRefusedUntilTheParentCanReadItsWorkspaceAgain(t *testing.T) {
	family := newTestFamily(t)
	var refusal error
	var revalidated []string
	family.revalidate = func(directory string) error {
		revalidated = append(revalidated, directory)
		return refusal
	}
	manager := family.manager(t, answering(func() agent.Provider { return &answeringProvider{} }))
	if _, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "first"}}); err != nil {
		t.Fatal(err)
	}
	name := untilFinished(t, manager, 1)[0].Subagent
	untilSettled(t, manager, name)
	if len(revalidated) != 0 {
		t.Errorf("a start revalidated %v", revalidated)
	}

	refusal = errors.New(family.workspace + " is not a directory you can read")
	want := name + " cannot take a follow-up: " + family.workspace + " is not a directory you can read"
	if sent, err := manager.Send(t.Context(), name, "second"); err == nil || err.Error() != want {
		t.Fatalf("the follow-up said %q, %v; want %q", sent, err, want)
	}
	select {
	case event := <-manager.GetEvents():
		t.Fatalf("a refused follow-up recorded %+v", event)
	default:
	}

	refusal = nil
	if _, err := manager.Send(t.Context(), name, "second"); err != nil {
		t.Fatal(err)
	}
	events := untilFinished(t, manager, 1)
	if answer := events[len(events)-1].Text; answer != "first then second" {
		t.Errorf("the follow-up after the refusal answered %q", answer)
	}
	if want := []string{family.workspace, family.workspace}; !slices.Equal(revalidated, want) {
		t.Errorf("the follow-ups revalidated %v, want %v", revalidated, want)
	}
}

func TestAQueuedFollowUpIsRefusedOnceTheParentCannotReadItsWorkspace(t *testing.T) {
	family := newTestFamily(t)
	family.revalidate = func(directory string) error { return errors.New(directory + " is not a directory you can read") }
	gate := make(chan struct{})
	manager := family.manager(t, answering(func() agent.Provider { return &gatedProvider{gate: gate} }))
	if _, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "first"}}); err != nil {
		t.Fatal(err)
	}
	name := manager.ListSnapshots()[0].Name
	if sent, err := manager.Send(t.Context(), name, "second"); err != nil || sent != "queued for "+name {
		t.Fatalf("the queued follow-up said %q, %v", sent, err)
	}
	close(gate)

	events := untilFinished(t, manager, 1)
	finish := events[len(events)-1]
	want := name + " cannot take a follow-up: " + family.workspace + " is not a directory you can read"
	if finish.Failure == nil || finish.Failure.FormatText() != want {
		t.Fatalf("the queued follow-up failed with %v, want %q", finish.Failure, want)
	}
	if finish.Text != "first" {
		t.Errorf("the child reported %q, want the answer it gave before the refusal", finish.Text)
	}
	stored, err := store.Read(family.directory, name)
	if err != nil {
		t.Fatal(err)
	}
	if stored.TurnCompletions != 1 || len(stored.Items) != 1 {
		t.Errorf("the refused run stored %d turns and %d items, want its one turn kept", stored.TurnCompletions, len(stored.Items))
	}
}

func TestSendRefusesAChildThatIsStoppingGoneOrReplaced(t *testing.T) {
	family := newTestFamily(t)
	stopping := family.manager(t, waiting())
	stopping.mutex.Lock()
	stopping.children["frugal-otter"] = &child{
		Name:   "frugal-otter",
		State:  subagentrecord.Stopping,
		cancel: func() {},
		over:   make(chan struct{}),
	}
	stopping.mutex.Unlock()
	if _, err := stopping.Send(t.Context(), "frugal-otter", "again"); err == nil || !strings.Contains(err.Error(), "is stopping") {
		t.Errorf("a message reached a stopping child: %v", err)
	}

	finished := newTestFamily(t)
	manager := finished.manager(t, answering(func() agent.Provider { return &answeringProvider{} }))
	if _, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "first"}, {Model: "anthropic/claude-opus-5", Prompt: "second"}}); err != nil {
		t.Fatal(err)
	}
	events := untilFinished(t, manager, 2)
	var names []string
	for _, event := range events {
		if event.Kind == subagentrecord.Started {
			names = append(names, event.Subagent)
		}
	}
	for _, name := range names {
		untilSettled(t, manager, name)
	}
	if err := os.RemoveAll(session.BuildDir(finished.directory, names[0])); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Send(t.Context(), names[0], "again"); err == nil || !strings.Contains(err.Error(), "is gone") {
		t.Errorf("a follow-up reached a child whose session is gone: %v", err)
	}
	if err := os.Rename(session.BuildDir(finished.directory, names[1]), session.BuildDir(finished.directory, names[0])); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Send(t.Context(), names[0], "again"); err == nil || !strings.Contains(err.Error(), "not the one") {
		t.Errorf("a follow-up reached a session that is not the child: %v", err)
	}
}

func TestAChildLeftRunningEndsWithWhatItsJournalHolds(t *testing.T) {
	family := newTestFamily(t)
	manager := family.manager(t, answering(func() agent.Provider { return &answeringProvider{} }))
	if _, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "partial"}, {Model: "anthropic/claude-opus-5", Prompt: "lost"}}); err != nil {
		t.Fatal(err)
	}
	events := untilFinished(t, manager, 2)
	var started []agent.Event
	for _, event := range events {
		if event.Kind == subagentrecord.Started {
			started = append(started, event)
		}
	}
	if err := os.RemoveAll(session.BuildDir(family.directory, started[1].Subagent)); err != nil {
		t.Fatal(err)
	}
	endings := BuildEndings(family.directory, started)
	if len(endings) != 2 {
		t.Fatalf("got %d endings for two unfinished children", len(endings))
	}
	if endings[0].Name != string(subagentrecord.Ended) || endings[0].Text != "partial" {
		t.Errorf("the first child ended as %+v", endings[0])
	}
	if usage := subagentrecord.UsageOf(endings[0]); usage == nil || usage.InputTokens != 100 {
		t.Errorf("the first child's usage came back as %+v", usage)
	}
	if usage := subagentrecord.UsageOf(endings[1]); usage != nil {
		t.Errorf("a child whose journal is gone was charged %+v rather than unknown", usage)
	}
}

func TestWithdrawingShellStopsOnlyTheChildrenHoldingOne(t *testing.T) {
	family := newTestFamily(t)
	manager := family.manager(t, waiting())
	*family.caps = caps.Read
	if _, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "read"}}); err != nil {
		t.Fatal(err)
	}
	*family.caps = caps.Read | caps.Shell
	if _, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "run"}}); err != nil {
		t.Fatal(err)
	}
	holder := manager.ListSnapshots()[1].Name
	if stopped := manager.StopLosing(caps.Shell); !slices.Equal(stopped, []string{holder}) {
		t.Errorf("withdrawing the shell stopped %v, want only %s", stopped, holder)
	}
	if reader := manager.ListSnapshots()[0]; reader.State != subagentrecord.Running {
		t.Errorf("a child with no shell was stopped as %s", reader.State)
	}
}

func TestWithdrawingSubagentsStopsEveryRunningChild(t *testing.T) {
	family := newTestFamily(t)
	manager := family.manager(t, waiting())
	*family.caps = caps.Read
	if _, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "read"}}); err != nil {
		t.Fatal(err)
	}
	*family.caps = caps.Read | caps.Shell
	if _, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "run"}}); err != nil {
		t.Fatal(err)
	}
	stopped := manager.StopLosing(caps.Subagents)
	if len(stopped) != 2 {
		t.Fatalf("withdrawing subagents stopped %v, want both children", stopped)
	}
	notice, isNoticed := subagentrecord.FormatAccessWithdrawnStopNotice(subagentrecord.BuildAccessWithdrawnStopEvent(stopped, caps.Subagents))
	if !isNoticed || notice != "Subagents "+strings.Join(stopped, ", ")+" stopped (subagents withdrawn)." {
		t.Errorf("got notice %q", notice)
	}
	if again := manager.StopLosing(caps.Write); len(again) != 0 {
		t.Errorf("withdrawing the workspace stopped %v", again)
	}
}

func TestAChildStoppedJustBeforeItsParentClosesIsRecordedAsStopped(t *testing.T) {
	manager := newTestFamily(t).manager(t, waiting())
	if _, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "wait"}}); err != nil {
		t.Fatal(err)
	}
	if stopped := manager.StopLosing(caps.Shell); len(stopped) != 1 {
		t.Fatalf("stopped %v", stopped)
	}
	go manager.Close()
	var finishes []agent.Event
	for event := range manager.GetEvents() {
		if event.Kind == subagentrecord.Finished {
			finishes = append(finishes, event)
		}
	}
	if len(finishes) != 1 || finishes[0].Name != string(subagentrecord.Stopped) {
		t.Errorf("a child stopped before its parent closed finished as %+v", finishes)
	}
}

func TestTheBarIsNeverHeldUpByAStartDoingIO(t *testing.T) {
	family := newTestFamily(t)
	resolving := make(chan struct{})
	release := make(chan struct{})
	manager, err := New(Options{
		Models:    []ChildModel{{Choice: model.Choice{Provider: "anthropic", ID: "claude-opus-5"}, Selection: model.Selection{Provider: "anthropic", Model: "claude-opus-5"}}},
		Directory: family.directory,
		Scratch:   family.scratch,
		Parent:    parentName,
		Factory:   waiting(),
		PickName:  func(int) int { return 0 },
		Caps:      func() caps.Set { return caps.Read },
		Workspace: func(string) (string, error) {
			close(resolving)
			<-release
			return family.workspace, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Close)
	started := make(chan error, 1)
	go func() {
		_, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "slow"}})
		started <- err
	}()
	<-resolving
	listed := make(chan []Snapshot, 1)
	go func() { listed <- manager.ListSnapshots() }()
	select {
	case snapshots := <-listed:
		if len(snapshots) != 0 {
			t.Errorf("a child was listed before it was started: %+v", snapshots)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("listing the children waited on a start doing I/O")
	}
	close(release)
	if err := <-started; err != nil {
		t.Fatal(err)
	}
}

type stallingProvider struct {
	answeringProvider
}

func (self *stallingProvider) Send(ctx context.Context, _ agent.Yield) (agent.Reply, error) {
	<-ctx.Done()
	return agent.Reply{}, ctx.Err()
}

func TestAStoppedChildIsToldWhyWhenItIsResumed(t *testing.T) {
	family := newTestFamily(t)
	manager := family.manager(t, answering(func() agent.Provider { return &stallingProvider{} }))
	if _, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "run the tests"}}); err != nil {
		t.Fatal(err)
	}
	name := manager.ListSnapshots()[0].Name
	if stopped := manager.StopLosing(caps.Shell); len(stopped) != 1 {
		t.Fatalf("stopped %v", stopped)
	}
	untilFinished(t, manager, 1)
	untilSettled(t, manager, name)
	stored, err := store.Read(family.directory, name)
	if err != nil {
		t.Fatal(err)
	}
	var history strings.Builder
	for _, item := range stored.Items {
		history.Write(item)
	}
	if want := "Turn stopped (shell execution withdrawn)."; !strings.Contains(history.String(), want) {
		t.Errorf("the child's history does not tell it %q: %s", want, history.String())
	}
}

func TestAFollowUpRunsOnTheModelTheChildStartedOn(t *testing.T) {
	family := newTestFamily(t)
	var opened []Child
	var openedMutex sync.Mutex
	factory := func(ctx context.Context, child Child) (Worker, error) {
		openedMutex.Lock()
		opened = append(opened, child)
		openedMutex.Unlock()
		return answering(func() agent.Provider { return &answeringProvider{} })(ctx, child)
	}
	configure := func(id string, effort string) *Manager {
		choice := model.Choice{Provider: "anthropic", ID: id, EffortLevels: []string{effort}}
		manager, err := New(Options{
			Directory: family.directory,
			Scratch:   family.scratch,
			Parent:    parentName,
			Models:    []ChildModel{{Choice: choice, Selection: model.Selection{Provider: "anthropic", Model: id, Effort: effort}}},
			Factory:   factory,
			PickName:  func(int) int { return 0 },
			Caps:      func() caps.Set { return caps.Read },
			Workspace: func(string) (string, error) { return family.workspace, nil },
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(manager.Close)
		return manager
	}
	first := configure("claude-opus-5", "high")
	if _, err := first.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5@high", Prompt: "first"}}); err != nil {
		t.Fatal(err)
	}
	events := untilFinished(t, first, 1)
	name := events[0].Subagent
	untilSettled(t, first, name)
	first.Close()

	second := configure("claude-sonnet-5", "low")
	second.Restore(events)
	if progress := second.ListProgress(); len(progress) != 1 || progress[0].Model.Selection != (model.Selection{Provider: "anthropic", Model: "claude-opus-5", Effort: "high"}) {
		t.Errorf("a restored child reads %+v, want the selection its own session records", progress)
	}
	if _, err := second.Send(t.Context(), name, "again"); err != nil {
		t.Fatal(err)
	}
	untilFinished(t, second, 1)
	untilSettled(t, second, name)
	stored, err := store.Read(family.directory, name)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Meta.Model != "claude-opus-5" || stored.Meta.ModelChoice == nil || stored.Meta.ModelChoice.ID != "claude-opus-5" {
		t.Errorf("a follow-up stored model %q and %+v, want the model the child started on", stored.Meta.Model, stored.Meta.ModelChoice)
	}
	openedMutex.Lock()
	defer openedMutex.Unlock()
	if len(opened) != 2 {
		t.Fatalf("opened %d runs, want two", len(opened))
	}
	for _, child := range opened {
		if child.Choice.ID != "claude-opus-5" || child.Selection.Model != "claude-opus-5" || child.Selection.Effort != "high" {
			t.Errorf("a run opened on %+v and %+v, want the model the child started on", child.Choice, child.Selection)
		}
	}

	replaced := slices.Clone(events)
	for index, event := range replaced {
		if event.Kind == subagentrecord.Started {
			replaced[index].ID = "another-session"
		}
	}
	third := configure("claude-sonnet-5", "low")
	third.Restore(replaced)
	if progress := third.ListProgress(); len(progress) != 1 || progress[0].Model.Selection != (model.Selection{}) {
		t.Errorf("a child whose session was replaced reads %+v, want no selection", progress)
	}

	if err := os.RemoveAll(session.BuildDir(family.directory, name)); err != nil {
		t.Fatal(err)
	}
	fourth := configure("claude-sonnet-5", "low")
	fourth.Restore(events)
	if progress := fourth.ListProgress(); len(progress) != 1 || progress[0].Model.Selection != (model.Selection{}) || progress[0].Model.Choice.ID != "claude-opus-5" {
		t.Errorf("a child whose session is gone reads %+v, want its recorded choice and no selection", progress)
	}
}

func TestLiveSpendPricesEachChildAtItsOwnModel(t *testing.T) {
	manager := newTestFamily(t).manager(t, waiting())
	usage := agent.Usage{InputTokens: 1_000_000}
	addChild := func(name string, prices agent.TokenPrices, isFast bool) {
		running := &child{
			Name:   name,
			State:  subagentrecord.Running,
			usage:  usage,
			meter:  metrics.NewMeter(&prices, isFast),
			cancel: func() {},
			choice: model.Choice{Prices: &prices},
		}
		running.meter.Charge(usage)
		manager.children[name] = running
	}
	manager.mutex.Lock()
	addChild("frugal-otter", agent.TokenPrices{Input: 3}, false)
	addChild("frugal-heron", agent.TokenPrices{Input: 7.5, FastMultiplier: 2}, true)
	manager.mutex.Unlock()
	if spend, isPriced := manager.CalculateLiveSpend(); !isPriced || spend != 18 {
		t.Errorf("live spend came to %v, priced %t, want 18 from each child's own prices", spend, isPriced)
	}
	manager.mutex.Lock()
	manager.children["frugal-adder"] = &child{
		Name:   "frugal-adder",
		State:  subagentrecord.Running,
		usage:  usage,
		cancel: func() {},
	}
	manager.mutex.Unlock()
	if _, isPriced := manager.CalculateLiveSpend(); isPriced {
		t.Error("a running child with no known prices was charged as free")
	}
}

func TestAFollowUpIsToldWhichOfItsToolsChanged(t *testing.T) {
	family := newTestFamily(t)
	change, err := toolset.BuildAvailabilityChangeEvent(
		toolset.Availability{"expose": toolset.ToolAvailable},
		toolset.Availability{"expose": toolset.ToolMissing},
	)
	if err != nil {
		t.Fatal(err)
	}
	provider := &answeringProvider{}
	manager := family.manager(t, func(ctx context.Context, child Child) (Worker, error) {
		worker, err := answering(func() agent.Provider { return provider })(ctx, child)
		if len(child.FrozenTools) > 0 || len(child.History) > 0 {
			worker.Changes = []agent.Event{change}
		}
		return worker, err
	})
	if _, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "first"}}); err != nil {
		t.Fatal(err)
	}
	name := untilFinished(t, manager, 1)[0].Subagent
	untilSettled(t, manager, name)
	if _, err := manager.Send(t.Context(), name, "again"); err != nil {
		t.Fatal(err)
	}
	untilFinished(t, manager, 1)
	untilSettled(t, manager, name)

	stored, err := store.Read(family.directory, name)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(stored.Events, func(event agent.Event) bool { return event.Kind == toolset.AvailabilityChange }) {
		t.Error("the child's journal does not record its tools changing")
	}
	if !strings.Contains(strings.Join(provider.prompts, "\n"), "expose") {
		t.Errorf("the child was not told its tools changed: %v", provider.prompts)
	}
}

func TestAStartWithAnUnavailableModelStartsNothing(t *testing.T) {
	family := newTestFamily(t)
	manager, err := New(Options{
		Directory: family.directory,
		Scratch:   family.scratch,
		Parent:    parentName,
		Factory:   waiting(),
		PickName:  func(int) int { return 0 },
		Caps:      func() caps.Set { return caps.Read },
		Workspace: func(string) (string, error) { return family.workspace, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Close)

	if _, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "one"}}); err == nil || err.Error() != noEligibleModelsError {
		t.Fatalf("got %v, want an unavailable-model refusal", err)
	}
	if snapshots := manager.ListSnapshots(); len(snapshots) != 0 {
		t.Errorf("a refused start left %+v behind", snapshots)
	}
}

func TestAReportNamesWhereItsChildWrites(t *testing.T) {
	family := newTestFamily(t)
	manager, err := New(Options{
		Models:      []ChildModel{{Choice: model.Choice{Provider: "anthropic", ID: "claude-opus-5"}, Selection: model.Selection{Provider: "anthropic", Model: "claude-opus-5"}}},
		Directory:   family.directory,
		Scratch:     family.scratch,
		Parent:      parentName,
		Factory:     answering(func() agent.Provider { return &answeringProvider{} }),
		PickName:    func(int) int { return 0 },
		Caps:        func() caps.Set { return caps.Read },
		Workspace:   func(string) (string, error) { return family.workspace, nil },
		ScratchNote: func(name string) string { return "its /tmp is your /tmp/subagents/" + name },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Close)
	if _, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "hello"}}); err != nil {
		t.Fatal(err)
	}
	name := untilFinished(t, manager, 1)[0].Subagent
	untilSettled(t, manager, name)
	report, err := manager.CollectOutput(nil)
	if err != nil {
		t.Fatal(err)
	}
	want := name + ": done (its /tmp is your /tmp/subagents/" + name + ")\n" +
		"confinement: oh let it write nothing and kept it off the network\n" +
		"journal: " + session.BuildJournalPath(family.directory, name) + "\nhello"
	if report != want {
		t.Errorf("the report read %q, want %q", report, want)
	}
}

type gatedProvider struct {
	answeringProvider

	gate chan struct{}
}

func (self *gatedProvider) Send(ctx context.Context, yield agent.Yield) (agent.Reply, error) {
	if self.gate != nil {
		select {
		case <-self.gate:
		case <-ctx.Done():
			return agent.Reply{}, ctx.Err()
		}
		self.gate = nil
	}
	return self.answeringProvider.Send(ctx, yield)
}

func TestAMessageSentToARunningChildIsReadBeforeItFinishes(t *testing.T) {
	family := newTestFamily(t)
	gate := make(chan struct{})
	manager := family.manager(t, answering(func() agent.Provider { return &gatedProvider{gate: gate} }))
	if _, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "first"}}); err != nil {
		t.Fatal(err)
	}
	name := manager.ListSnapshots()[0].Name
	result, err := manager.Send(t.Context(), name, "again")
	if err != nil || !strings.Contains(result, "queued") {
		t.Fatalf("a message to a running child came back %q, %v", result, err)
	}
	close(gate)
	events := untilFinished(t, manager, 1)
	var kinds []agent.Kind
	for _, event := range events {
		kinds = append(kinds, event.Kind)
	}
	if want := []agent.Kind{subagentrecord.Started, subagentrecord.Sent, subagentrecord.Finished}; !slices.Equal(kinds, want) {
		t.Fatalf("the parent recorded %v, want %v", kinds, want)
	}
	finish := events[len(events)-1]
	if want := "first\n\nfirst then again"; finish.Text != want {
		t.Errorf("the child reported %q, want both answers of its run as %q", finish.Text, want)
	}
	if usage := subagentrecord.UsageOf(finish); usage == nil || usage.InputTokens != 200 {
		t.Errorf("the run was charged %+v, want both requests", usage)
	}
	stored, err := store.Read(family.directory, name)
	if err != nil {
		t.Fatal(err)
	}
	if stored.TurnCompletions != 1 {
		t.Errorf("the child journal holds %d turns, want the message read within one", stored.TurnCompletions)
	}

	endings := BuildEndings(family.directory, events[:2])
	if len(endings) != 1 || endings[0].Text != "first\n\nfirst then again" {
		t.Fatalf("a run left unfinished ended as %+v", endings)
	}
	if usage := subagentrecord.UsageOf(endings[0]); usage == nil || usage.InputTokens != 200 {
		t.Errorf("a run left unfinished was charged %+v from the message that opened it", usage)
	}
}

func TestAStatusSaysHowFarEachChildHasGot(t *testing.T) {
	family := newTestFamily(t)
	now := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	manager, err := New(Options{
		Models:    []ChildModel{{Choice: model.Choice{Provider: "anthropic", ID: "claude-opus-5"}, Selection: model.Selection{Provider: "anthropic", Model: "claude-opus-5"}}},
		Directory: family.directory,
		Scratch:   family.scratch,
		Parent:    parentName,
		Factory:   waiting(),
		PickName:  func(int) int { return 0 },
		Caps:      func() caps.Set { return caps.Read },
		Workspace: func(string) (string, error) { return family.workspace, nil },
		Now:       func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Close)
	manager.mutex.Lock()
	manager.children["frugal-otter"] = &child{
		Name:         "frugal-otter",
		State:        subagentrecord.Running,
		StartedAt:    now.Add(-90 * time.Second),
		cancel:       func() {},
		selection:    model.Selection{Provider: "anthropic", Model: "claude-opus-5", Effort: "high"},
		choice:       model.Choice{Prices: &agent.TokenPrices{Input: 3, Output: 15}},
		usage:        agent.Usage{InputTokens: 2_000_000, OutputTokens: 10_000},
		toolCalls:    12,
		lastIntent:   "Reading the parser",
		activityKind: agent.ModelMessageEvent,
		liveActivity: "first\nsecond\nthird\nfourth\nfifth\nsixth",
	}
	manager.children["frugal-heron"] = &child{
		Name:         "frugal-heron",
		State:        subagentrecord.Done,
		cancel:       func() {},
		choice:       model.Choice{Provider: "anthropic", ID: "claude-opus-5"},
		activityKind: agent.ModelMessageEvent,
		liveActivity: "settled activity does not appear here",
	}
	manager.order = append(manager.order, "frugal-otter", "frugal-heron")
	manager.mutex.Unlock()
	status, err := manager.DescribeStatus(nil)
	if err != nil {
		t.Fatal(err)
	}
	want := "frugal-otter: running (1m 30s; on anthropic/claude-opus-5@high; 12 tool calls; 2Mt in, 10Kt out; last: Reading the parser)\n" +
		"recent activity:\n  second\n  third\n  fourth\n  fifth\n  sixth\n" +
		"frugal-heron: done (on anthropic/claude-opus-5)"
	if status != want {
		t.Errorf("the status read\n%s\nwant\n%s", status, want)
	}
}

func TestAReportSaysWhatTheUmweltHeldItsChildTo(t *testing.T) {
	for _, test := range []struct {
		caps caps.Set
		want string
	}{
		{caps.Read, "write nothing"},
		{caps.Read | caps.Shell, "write only its own scratch"},
	} {
		manager := newTestFamily(t).manager(t, waiting())
		manager.mutex.Lock()
		manager.children["frugal-otter"] = &child{Name: "frugal-otter", State: subagentrecord.Done, caps: test.caps}
		manager.mutex.Unlock()
		if got := manager.formatAttestation("frugal-otter"); !strings.Contains(got, test.want) {
			t.Errorf("a child holding %v was attested as %q, want %q", test.caps, got, test.want)
		}
	}
	manager := newTestFamily(t).manager(t, waiting())
	manager.mutex.Lock()
	manager.children["frugal-otter"] = &child{Name: "frugal-otter", State: subagentrecord.Done}
	manager.mutex.Unlock()
	if got := manager.formatAttestation("frugal-otter"); got != "" {
		t.Errorf("a restored child whose run nobody saw was attested as %q", got)
	}
}

func TestARunReportsEveryAnswerItGaveButNotItsNarration(t *testing.T) {
	message := func(text string) agent.Event { return agent.Event{Kind: agent.ModelMessageEvent, Text: text} }
	user := func(text string) agent.Event { return agent.Event{Kind: agent.UserMessageEvent, Text: text} }
	request := agent.Event{Kind: agent.ToolCallRequestEvent}
	result := agent.Event{Kind: agent.ToolCallResultEvent}
	reasoning := agent.Event{Kind: agent.ModelReasoningEvent, Text: "thinking"}
	for _, test := range []struct {
		name   string
		events []agent.Event
		want   string
	}{
		{"one answer", []agent.Event{user("task"), message("done")}, "done"},
		{"narration before calls", []agent.Event{user("task"), message("let me look"), request, result, message("done")}, "done"},
		{
			"a message read between calls",
			[]agent.Event{user("task"), message("let me look"), request, result, user("also this"), reasoning, message("both done")},
			"both done",
		},
		{
			"a message read after an answer",
			[]agent.Event{user("task"), request, result, message("the table"), user("also this"), reasoning, message("the largest file")},
			"the table\n\nthe largest file",
		},
		{"an answer cut off before it began", []agent.Event{user("task"), request, result}, ""},
	} {
		if got := findRunAnswer(test.events); got != test.want {
			t.Errorf("%s: reported %q, want %q", test.name, got, test.want)
		}
	}
}

func TestAMessageToAChildThatIsFinishingBecomesAFollowUp(t *testing.T) {
	family := newTestFamily(t)
	gate := make(chan struct{})
	manager := family.manager(t, answering(func() agent.Provider { return &gatedProvider{gate: gate} }))
	if _, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "first"}}); err != nil {
		t.Fatal(err)
	}
	name := manager.ListSnapshots()[0].Name
	manager.mutex.Lock()
	manager.children[name].inbox = nil
	manager.mutex.Unlock()
	type sent struct {
		result string
		err    error
	}
	results := make(chan sent, 1)
	go func() {
		result, err := manager.Send(t.Context(), name, "again")
		results <- sent{result, err}
	}()
	for manager.launchMutex.TryLock() {
		manager.launchMutex.Unlock()
		time.Sleep(time.Millisecond)
	}
	close(gate)
	outcome := <-results
	if outcome.err != nil || outcome.result != "sent to "+name {
		t.Fatalf("a message to a finishing child came back %q, %v", outcome.result, outcome.err)
	}
	events := untilFinished(t, manager, 2)
	var kinds []agent.Kind
	for _, event := range events {
		kinds = append(kinds, event.Kind)
	}
	want := []agent.Kind{subagentrecord.Started, subagentrecord.Finished, subagentrecord.Sent, subagentrecord.Finished}
	if !slices.Equal(kinds, want) {
		t.Fatalf("the parent recorded %v, want the message to wait for the finish and open a run of its own", kinds)
	}
	if answer := events[len(events)-1].Text; answer != "first then again" {
		t.Errorf("the follow-up answered %q", answer)
	}
}

func TestABroadcastReachesEveryRunningChildAndNoOther(t *testing.T) {
	family := newTestFamily(t)
	gates := map[string]chan struct{}{}
	var gatesMutex sync.Mutex
	manager := family.manager(t, func(ctx context.Context, child Child) (Worker, error) {
		gatesMutex.Lock()
		gate := make(chan struct{})
		gates[child.Name] = gate
		gatesMutex.Unlock()
		return answering(func() agent.Provider { return &gatedProvider{gate: gate} })(ctx, child)
	})
	if _, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "first"}}); err != nil {
		t.Fatal(err)
	}
	open := func(name string) {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			gatesMutex.Lock()
			gate := gates[name]
			gatesMutex.Unlock()
			if gate != nil {
				close(gate)
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("%s never asked its model anything", name)
	}
	finished := manager.ListSnapshots()[0].Name
	open(finished)
	untilFinished(t, manager, 1)
	untilSettled(t, manager, finished)
	if _, err := manager.Broadcast(t.Context(), "anyone?"); err == nil || err.Error() != "no subagent is running; send one a message by name to wake it up" {
		t.Errorf("a broadcast with nobody running came back %v", err)
	}
	if _, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "second"}, {Model: "anthropic/claude-opus-5", Prompt: "third"}}); err != nil {
		t.Fatal(err)
	}
	queued, err := manager.Broadcast(t.Context(), "again")
	if err != nil {
		t.Fatal(err)
	}
	var running []string
	for _, snapshot := range manager.ListSnapshots() {
		if snapshot.Name != finished {
			running = append(running, snapshot.Name)
		}
	}
	if !slices.Equal(queued, running) {
		t.Fatalf("the broadcast reached %v, want the running %v and not the finished %s", queued, running, finished)
	}
	for _, name := range running {
		open(name)
	}
	var answers []string
	for _, event := range untilFinished(t, manager, 2) {
		if event.Kind == subagentrecord.Finished {
			answers = append(answers, event.Text)
		}
	}
	slices.Sort(answers)
	if want := []string{"second\n\nsecond then again", "third\n\nthird then again"}; !slices.Equal(answers, want) {
		t.Errorf("the children answered %q, want each to read the broadcast", answers)
	}
}

func TestProgressSaysHowLongEachChildRanAndWhatItLastDid(t *testing.T) {
	family := newTestFamily(t)
	now := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	manager, err := New(Options{
		Models:    []ChildModel{{Choice: model.Choice{Provider: "anthropic", ID: "claude-opus-5"}, Selection: model.Selection{Provider: "anthropic", Model: "claude-opus-5"}}},
		Directory: family.directory,
		Scratch:   family.scratch,
		Parent:    parentName,
		Factory:   waiting(),
		PickName:  func(int) int { return 0 },
		Caps:      func() caps.Set { return caps.Read },
		Workspace: func(string) (string, error) { return family.workspace, nil },
		Now:       func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Close)
	manager.mutex.Lock()
	manager.children["frugal-otter"] = &child{
		Name:       "frugal-otter",
		State:      subagentrecord.Running,
		StartedAt:  now.Add(-90 * time.Second),
		cancel:     func() {},
		toolCalls:  12,
		lastIntent: "Reading the parser",
		choice:     model.Choice{Name: "Claude Haiku"},
		selection:  model.Selection{Effort: "med"},
	}
	manager.children["frugal-heron"] = &child{
		Name:      "frugal-heron",
		State:     subagentrecord.Done,
		StartedAt: now.Add(-time.Hour),
		EndedAt:   now.Add(-59 * time.Minute),
		cancel:    func() {},
	}
	manager.children["frugal-wren"] = &child{
		Name:   "frugal-wren",
		State:  subagentrecord.Ended,
		cancel: func() {},
		choice: model.Choice{ID: "claude-opus-5"},
	}
	manager.order = append(manager.order, "frugal-otter", "frugal-heron", "frugal-wren")
	manager.mutex.Unlock()
	progress := manager.ListProgress()
	if len(progress) != 3 {
		t.Fatalf("got %d children, want 3", len(progress))
	}
	if otter := progress[0]; otter.Duration != 90*time.Second {
		t.Errorf("a running child's progress was %+v", otter)
	}
	if heron := progress[1]; heron.Duration != time.Minute {
		t.Errorf("a finished child ran for %v, want the minute between its start and end", heron.Duration)
	}
	if wren := progress[2]; wren.Duration != 0 || wren.IsTimed {
		t.Errorf("a restored child nobody timed ran for %v, timed %t", wren.Duration, wren.IsTimed)
	}
	if !progress[0].IsTimed || progress[0].Model.Choice.Name != "Claude Haiku" || progress[0].Model.Selection.Effort != "med" || progress[2].Model.Choice.ID != "claude-opus-5" {
		t.Errorf("the children's models read %+v and %+v", progress[0].Model, progress[2].Model)
	}
}

func TestModelActivityFlashesOncePerBurst(t *testing.T) {
	at := time.Date(2026, time.March, 18, 12, 0, 0, 0, time.UTC)
	manager := &Manager{options: Options{Now: func() time.Time { return at }}, activity: make(chan struct{}, 1)}
	current := &child{Name: "tame-adder"}
	modelText := agent.Update{Delta: &agent.Delta{Kind: agent.ModelMessageEvent, Text: "hello"}}
	manager.markActivity(current, agent.Update{Event: &agent.Event{Kind: agent.ToolCallResultEvent}})
	if !current.ActivityAt.IsZero() {
		t.Fatal("a tool result triggered a model activity flash")
	}
	manager.markActivity(current, modelText)
	if !current.ActivityAt.Equal(at) {
		t.Fatalf("model text flashed at %s, want %s", current.ActivityAt, at)
	}
	select {
	case <-manager.GetActivity():
	default:
		t.Fatal("new model activity did not wake the screen")
	}
	at = at.Add(time.Second)
	manager.markActivity(current, agent.Update{Event: &agent.Event{Kind: agent.ToolCallRequestEvent}})
	if !current.ActivityAt.Equal(at.Add(-time.Second)) {
		t.Fatal("activity extended the flash instead of letting it go dark")
	}
	select {
	case <-manager.GetActivity():
		t.Fatal("continuous activity woke the screen during the pause")
	default:
	}
	at = at.Add(time.Second)
	manager.markActivity(current, agent.Update{Event: &agent.Event{Kind: agent.ToolCallRequestEvent}})
	if !current.ActivityAt.Equal(at) {
		t.Fatal("a later tool call did not start another flash")
	}
	select {
	case <-manager.GetActivity():
	default:
		t.Fatal("the later flash did not wake the screen")
	}
}

func TestLiveActivityMarksTheEndpointsOwnWordsInline(t *testing.T) {
	manager := &Manager{options: Options{Now: time.Now}, activity: make(chan struct{}, 1)}
	current := &child{Name: "frugal-otter", State: subagentrecord.Running}
	manager.markActivity(current, agent.Update{Event: &agent.Event{
		Kind:    agent.RetryingEvent,
		Failure: &agent.Failure{Kind: agent.StreamFailure, Code: "overloaded_error", Message: "Overloaded"},
	}})
	manager.markActivity(current, agent.Update{Event: &agent.Event{
		Kind:    agent.FailureEvent,
		Failure: &agent.Failure{Kind: agent.HTTPStatusFailure, HTTPStatus: 502, Body: "bad gateway"},
	}})
	want := "retry: Overloaded\nerror: HTTP 502: bad gateway"
	if current.liveActivity != want {
		t.Fatalf("the live activity was kept as %q, want %q", current.liveActivity, want)
	}
}

func TestAStatusTracksCompleteLiveActivity(t *testing.T) {
	manager := &Manager{options: Options{Now: time.Now}, activity: make(chan struct{}, 1)}
	current := &child{Name: "frugal-otter", State: subagentrecord.Running}
	manager.markActivity(current, agent.Update{Delta: &agent.Delta{Kind: agent.ModelMessageEvent, Text: "hello"}})
	manager.markActivity(current, agent.Update{Delta: &agent.Delta{Kind: agent.ModelMessageEvent, Text: " there"}})
	manager.markActivity(current, agent.Update{Delta: &agent.Delta{Kind: agent.ModelReasoningEvent, Text: "checking"}})
	manager.markActivity(current, agent.Update{Event: &agent.Event{
		Kind:   agent.ToolCallRequestEvent,
		Name:   "bash",
		Intent: "Running the tests",
	}})
	manager.markActivity(current, agent.Update{Event: &agent.Event{
		Kind:   agent.ToolCallResultEvent,
		Name:   "bash",
		Text:   "command failed",
		Status: agent.ErrorStatus,
	}})
	manager.markActivity(current, agent.Update{Event: &agent.Event{
		Kind:    agent.RetryingEvent,
		Failure: &agent.Failure{Kind: agent.GenericFailure, Message: "connection reset"},
	}})
	want := "hello there\nchecking\ncalling bash: Running the tests\nerror from bash: command failed\nretry: connection reset"
	if current.liveActivity != want {
		t.Fatalf("the live activity was kept as %q, want %q", current.liveActivity, want)
	}
	manager.resetLiveActivity(current)
	if current.activityKind != "" || current.liveActivity != "" {
		t.Fatalf("the next response inherited %q of kind %q", current.liveActivity, current.activityKind)
	}
	manager.markActivity(current, agent.Update{Delta: &agent.Delta{
		Kind: agent.ModelMessageEvent,
		Text: strings.Repeat("x", liveActivityBytes) + "£",
	}})
	if len(current.liveActivity) > liveActivityBytes || !utf8.ValidString(current.liveActivity) {
		t.Fatalf("the bounded activity has %d bytes or invalid UTF-8", len(current.liveActivity))
	}
}

func TestLiveToolResultsShowOutcomesWithoutSuccessfulPayloads(t *testing.T) {
	for _, test := range []struct {
		event agent.Event
		want  string
	}{
		{event: agent.Event{Name: "bash", Status: agent.SuccessStatus, Text: "secret successful output"}, want: "bash completed"},
		{event: agent.Event{Name: "bash", Status: agent.ErrorStatus, Text: "exit status 1"}, want: "error from bash: exit status 1"},
		{
			event: agent.Event{Name: "bash", Status: agent.SuccessStatus, Failure: &agent.Failure{Kind: agent.GenericFailure, Message: "broken"}},
			want:  "error from bash: broken",
		},
		{event: agent.Event{Name: "bash", Status: agent.CancelledStatus, Text: "parent stopped it"}, want: "bash cancelled: parent stopped it"},
		{event: agent.Event{Name: "bash", Status: agent.WarningStatus, Text: "nearly full"}, want: "warning from bash: nearly full"},
		{event: agent.Event{Name: "bash", Status: agent.InfoStatus, Text: "scheduled"}, want: "update from bash: scheduled"},
		{event: agent.Event{Text: "unknown status"}, want: "result from tool: unknown status"},
	} {
		if got := formatLiveToolResult(test.event); got != test.want {
			t.Errorf("%s result became %q, want %q", test.event.Status, got, test.want)
		}
	}
}

func TestInvalidSelectionsRefuseTheWholeBatchBeforePersisting(t *testing.T) {
	for _, written := range []string{"", " ", "anthropic/unknown", "opus", "anthropic/claude-opus-5@unknown"} {
		t.Run(written, func(t *testing.T) {
			family := newTestFamily(t)
			manager := family.manager(t, waiting())
			if _, err := manager.Start(t.Context(), "", []subagent.Task{
				{Model: "anthropic/claude-opus-5", Prompt: "valid"},
				{Model: written, Prompt: "invalid"},
			}); err == nil {
				t.Fatal("accepted an invalid selection")
			}
			if len(manager.ListSnapshots()) != 0 {
				t.Fatal("a refused batch started a child")
			}
			if names, err := session.ListStoredNames(family.directory); err == nil && len(names) != 0 {
				t.Errorf("a refused batch persisted child sessions: %v", names)
			}
		})
	}
}

func TestTheCatalogueListsEachSelectionWithItsDescription(t *testing.T) {
	manager := newTestFamily(t).manager(t, waiting())
	haiku := model.Choice{Provider: "anthropic", ID: "claude-haiku-5.5", EffortLevels: []string{"low", "high"}, ContextWindowTokens: 200000}
	manager.Reconfigure(Catalogue{Models: []ChildModel{
		{Choice: haiku, Selection: model.Selection{Provider: "anthropic", Model: "claude-haiku-5.5", Effort: "high"}, Description: "exploration work"},
		{Choice: haiku, Selection: model.Selection{Provider: "anthropic", Model: "claude-haiku-5.5", Effort: "low"}, Description: "exploration work"},
		{Choice: model.Choice{Provider: "opencode-go", ID: "step-5-preview-free"}, Selection: model.Selection{Provider: "opencode-go", Model: "step-5-preview-free"}},
		{Choice: model.Choice{Provider: "ollama", ID: "future-local-model", EffortLevels: []string{"high"}}, Selection: model.Selection{Provider: "ollama", Model: "future-local-model", Effort: "high"}},
	}})
	want := modelSelectionGuide + "\n\n" +
		"- anthropic/claude-haiku-5.5@high: exploration work\n" +
		"- anthropic/claude-haiku-5.5@low: exploration work\n" +
		"- opencode-go/step-5-preview-free\n" +
		"- ollama/future-local-model@high"
	if got := manager.DescribeModels(); got != want {
		t.Errorf("models returned %q, want %q", got, want)
	}
	selected, err := manager.selectModels([]subagent.Task{{Model: "anthropic/claude-haiku-5.5@low"}, {Model: "opencode-go/step-5-preview-free"}})
	if err != nil || len(selected) != 2 || selected[0].Selection.Effort != "low" || selected[1].Selection.Effort != "" {
		t.Errorf("catalogue selections resolved to %+v, %v", selected, err)
	}
	manager.Reconfigure(Catalogue{})
	if got := manager.DescribeModels(); got != noEligibleModels {
		t.Errorf("an empty catalogue returned %q", got)
	}
	if _, err := manager.selectModels([]subagent.Task{{Model: "anthropic/claude-haiku-5.5@low"}}); err == nil || err.Error() != noEligibleModelsError {
		t.Errorf("an empty catalogue selected with %v", err)
	}
}

func TestASelectionMustBeCopiedExactlyFromTheCatalogue(t *testing.T) {
	manager := newTestFamily(t).manager(t, waiting())
	manager.Reconfigure(Catalogue{Models: []ChildModel{{
		Choice:    model.Choice{Provider: "codex", ID: "gpt-6-luna", EffortLevels: []string{"low", "high"}},
		Selection: model.Selection{Provider: "codex", Model: "gpt-6-luna", Effort: "high"},
	}}})
	for _, written := range []string{"codex/gpt-6-luna", "codex/gpt-6-luna@h", "codex/gpt-6-luna@low", "luna@high", "codex/gpt-6-luna@high+fast"} {
		_, err := manager.selectModels([]subagent.Task{{Model: written}})
		if err == nil {
			t.Errorf("accepted %q, which the catalogue does not list", written)
		} else if !strings.Contains(err.Error(), "- codex/gpt-6-luna@high") {
			t.Errorf("refusing %q did not repeat the catalogue: %v", written, err)
		}
	}
	selectedModels, err := manager.selectModels([]subagent.Task{{Model: "codex/gpt-6-luna@high"}})
	if err != nil || len(selectedModels) != 1 || selectedModels[0].Selection.IsFast {
		t.Errorf("the listed selection resolved to %+v, %v", selectedModels, err)
	}
}

type messagingProvider struct {
	isSent bool
}

func (self *messagingProvider) Configure(string, []tool.Definition)   {}
func (self *messagingProvider) AddUserMessage(string)                 {}
func (self *messagingProvider) AddToolResults([]agent.ToolCallResult) {}

func (self *messagingProvider) Send(_ context.Context, yield agent.Yield) (agent.Reply, error) {
	if !self.isSent {
		self.isSent = true
		return agent.Reply{Calls: []agent.ToolCall{{ID: "message-1", Name: messageparent.Name, Arguments: `{"message":"halfway there"}`}}}, nil
	}
	yield(agent.Output{Kind: agent.ModelMessageEvent, Text: "all done"})
	yield(agent.Output{Kind: agent.ModelMessageEvent, Done: true})
	return agent.Reply{}, nil
}

func TestAChildMessagesItsParentBeforeItFinishes(t *testing.T) {
	manager := newTestFamily(t).manager(t, func(_ context.Context, child Child) (Worker, error) {
		tools := []tool.Tool{messageparent.New(child.MessageParent)}
		return Worker{Agent: agent.New("child", &messagingProvider{}, tools), Tools: tools, Close: func() {}}, nil
	})
	if _, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "work"}}); err != nil {
		t.Fatal(err)
	}
	events := untilFinished(t, manager, 1)
	var kinds []agent.Kind
	for _, event := range events {
		kinds = append(kinds, event.Kind)
	}
	if want := []agent.Kind{subagentrecord.Started, subagentrecord.Received, subagentrecord.Finished}; !slices.Equal(kinds, want) {
		t.Fatalf("the parent recorded %v, want %v", kinds, want)
	}
	if events[1].Text != "halfway there" || events[1].Subagent != events[0].Subagent {
		t.Errorf("the parent received %+v", events[1])
	}
	if events[2].Text != "all done" {
		t.Errorf("the message joined the answer: %q", events[2].Text)
	}
}

func TestAStoppingChildCannotMessageItsParent(t *testing.T) {
	children := make(chan Child, 1)
	manager := newTestFamily(t).manager(t, func(ctx context.Context, child Child) (Worker, error) {
		children <- child
		return waiting()(ctx, child)
	})
	if _, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "wait"}}); err != nil {
		t.Fatal(err)
	}
	child := <-children
	if _, err := manager.Stop(nil); err != nil {
		t.Fatal(err)
	}
	if err := child.MessageParent(t.Context(), "too late"); err == nil {
		t.Error("a stopping child reached its parent")
	}
}

func TestNoChildIsLaterNamedAfterAnEarlierAlias(t *testing.T) {
	probe := newTestFamily(t).manager(t, waiting())
	if _, err := probe.Start(t.Context(), "", slices.Repeat([]subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "wait"}}, 2)); err != nil {
		t.Fatal(err)
	}
	secondName := probe.ListSnapshots()[1].Name
	manager := newTestFamily(t).manager(t, waiting())
	if _, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "first", Alias: secondName}}); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "second"}}); err != nil {
		t.Fatal(err)
	}
	for _, snapshot := range manager.ListSnapshots() {
		if snapshot.Name == secondName {
			t.Errorf("a later child took the name an earlier one answers to: %+v", manager.ListSnapshots())
		}
	}
}

func TestAChildAnswersToTheAliasItsTaskGaveIt(t *testing.T) {
	family := newTestFamily(t)
	manager := family.manager(t, answering(func() agent.Provider { return &answeringProvider{} }))
	result, err := manager.Start(t.Context(), "", []subagent.Task{
		{Model: "anthropic/claude-opus-5", Prompt: "first", Alias: "core"},
		{Model: "anthropic/claude-opus-5", Prompt: "second"},
	})
	if err != nil {
		t.Fatal(err)
	}
	events := untilFinished(t, manager, 2)
	var names []string
	for _, event := range events {
		if event.Kind != subagentrecord.Started {
			continue
		}
		names = append(names, event.Subagent)
		origin, _ := subagentrecord.DecodeOrigin(event)
		if want := map[bool]string{true: "core"}[len(names) == 1]; origin.Alias != want {
			t.Errorf("%s was recorded with the alias %q, want %q", event.Subagent, origin.Alias, want)
		}
	}
	for _, name := range names {
		untilSettled(t, manager, name)
	}
	if want := "started " + names[0] + " (core), " + names[1] + ";"; !strings.HasPrefix(result, want) {
		t.Errorf("the start said %q, want it to open %q", result, want)
	}
	for _, task := range []subagent.Task{
		{Model: "anthropic/claude-opus-5", Prompt: "third", Alias: "core"},
		{Model: "anthropic/claude-opus-5", Prompt: "third", Alias: names[1]},
	} {
		if _, err := manager.Start(t.Context(), "", []subagent.Task{task}); err == nil || !strings.Contains(err.Error(), "already taken") {
			t.Errorf("the alias %q was given twice: %v", task.Alias, err)
		}
	}
	status, err := manager.DescribeStatus([]string{"core"})
	if err != nil || !strings.HasPrefix(status, names[0]+" (core): done") {
		t.Errorf("the status by alias said %q, %v", status, err)
	}
	output, err := manager.CollectOutput([]string{"core"})
	if err != nil || !strings.Contains(output, "\nfirst") {
		t.Errorf("the output by alias said %q, %v", output, err)
	}
	if sent, err := manager.Send(t.Context(), "core", "again"); err != nil || sent != "sent to "+names[0] {
		t.Fatalf("the follow-up by alias said %q, %v", sent, err)
	}
	if followUp := untilFinished(t, manager, 1); followUp[len(followUp)-1].Text != "first then again" {
		t.Errorf("the follow-up by alias answered %q", followUp[len(followUp)-1].Text)
	}
	untilSettled(t, manager, names[0])

	restored := family.manager(t, waiting())
	restored.Restore(events)
	if status, err := restored.DescribeStatus([]string{"core"}); err != nil || !strings.HasPrefix(status, names[0]+" (core)") {
		t.Errorf("a restored child no longer answered to its alias: %q, %v", status, err)
	}
	if _, err := restored.Start(t.Context(), "", []subagent.Task{{Model: "anthropic/claude-opus-5", Prompt: "wait", Alias: "slow"}}); err != nil {
		t.Fatal(err)
	}
	if stopped, err := restored.Stop([]string{"slow"}); err != nil || !strings.HasPrefix(stopped, "stopping frugal-") {
		t.Errorf("stopping by alias said %q, %v", stopped, err)
	}
}

func TestTwoTasksInOneCallCannotClaimTheSameAlias(t *testing.T) {
	manager := newTestFamily(t).manager(t, waiting())
	_, err := manager.Start(t.Context(), "", []subagent.Task{
		{Model: "anthropic/claude-opus-5", Prompt: "one", Alias: "twin"},
		{Model: "anthropic/claude-opus-5", Prompt: "two", Alias: "twin"},
	})
	if err == nil || !strings.Contains(err.Error(), "already taken") {
		t.Fatalf("two tasks claimed one alias in one call: %v", err)
	}
}

func TestALabelledStartTakesAReservedMemberAndCarriesItsIdentity(t *testing.T) {
	family := newTestFamily(t)
	var opened []Child
	var openedMutex sync.Mutex
	factory := func(ctx context.Context, child Child) (Worker, error) {
		openedMutex.Lock()
		opened = append(opened, child)
		openedMutex.Unlock()
		return waiting()(ctx, child)
	}
	haiku := ChildModel{Choice: model.Choice{Provider: "anthropic", ID: "claude-haiku-5", Name: "Claude Haiku 5"}, Selection: model.Selection{Provider: "anthropic", Model: "claude-haiku-5", Effort: "high"}}
	luna := ChildModel{Choice: model.Choice{Provider: "codex", ID: "gpt-6-luna"}, Selection: model.Selection{Provider: "codex", Model: "gpt-6-luna", Effort: "medium"}}
	var reservedLabels []string
	turn := 0
	manager, err := New(Options{
		Directory: family.directory,
		Scratch:   family.scratch,
		Parent:    parentName,
		Models: []ChildModel{{
			Label:        "explorer",
			Description:  "reading code",
			SystemPrompt: "You explore.",
			Members:      []ChildModel{haiku, luna},
		}},
		Factory:   factory,
		PickName:  func(int) int { return 0 },
		Workspace: func(string) (string, error) { return family.workspace, nil },
		Caps:      func() caps.Set { return caps.Read },
		ReserveMember: func(label string, members []ChildModel) (ChildModel, error) {
			reservedLabels = append(reservedLabels, label)
			member := members[turn%len(members)]
			turn++
			return member, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Close)

	if got := manager.DescribeModels(); got != modelSelectionGuide+"\n\n- explorer: reading code" {
		t.Errorf("the catalogue reads %q", got)
	}
	if _, err := manager.Start(t.Context(), "", []subagent.Task{
		{Model: "explorer", Prompt: "one", Intent: "Exploring one"},
		{Model: "explorer", Prompt: "two", Intent: "Exploring two"},
	}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(reservedLabels, []string{"explorer", "explorer"}) {
		t.Errorf("reserved %v", reservedLabels)
	}
	var started []agent.Event
	for len(started) < 2 {
		if event := <-manager.GetEvents(); event.Kind == subagentrecord.Started {
			started = append(started, event)
		}
	}
	for _, event := range started {
		origin, _ := subagentrecord.DecodeOrigin(event)
		if origin.Label != "explorer" {
			t.Errorf("%s started without its label: %+v", event.Subagent, origin)
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		openedMutex.Lock()
		count := len(opened)
		openedMutex.Unlock()
		if count == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the children never opened")
		}
		time.Sleep(time.Millisecond)
	}
	openedMutex.Lock()
	var models []string
	for _, child := range opened {
		models = append(models, child.Selection.String())
		if child.ModelPrompt != "You explore." {
			t.Errorf("%s opened with model prompt %q", child.Name, child.ModelPrompt)
		}
	}
	openedMutex.Unlock()
	slices.Sort(models)
	if !slices.Equal(models, []string{"anthropic/claude-haiku-5@high", "codex/gpt-6-luna@medium"}) {
		t.Errorf("the explorers opened on %v", models)
	}

	status, err := manager.DescribeStatus(nil)
	if err != nil || !strings.Contains(status, "as explorer") || strings.Contains(status, "haiku") || strings.Contains(status, "luna") {
		t.Errorf("the status shown to the parent reads %q, %v", status, err)
	}
	var shownModels []string
	for _, progress := range manager.ListProgress() {
		shownModels = append(shownModels, progress.Model.Label+" "+progress.Model.Selection.String())
	}
	slices.Sort(shownModels)
	if !slices.Equal(shownModels, []string{"explorer anthropic/claude-haiku-5@high", "explorer codex/gpt-6-luna@medium"}) {
		t.Errorf("the person sees %v", shownModels)
	}
}

func TestProvisionalDeltaOnlyContainsTheCurrentBlock(t *testing.T) {
	current := &child{Name: "tame-adder", State: subagentrecord.Running}
	manager := &Manager{options: Options{Now: time.Now}, children: map[string]*child{current.Name: current}}
	check := func(want agent.Delta) {
		t.Helper()
		got, isRunning, err := manager.ReadConversation(current.Name, func() error { return nil })
		if err != nil || !isRunning || got != want {
			t.Fatalf("got %+v, running %t, error %v, want %+v", got, isRunning, err, want)
		}
	}
	check(agent.Delta{})
	manager.markActivity(current, agent.Update{Delta: &agent.Delta{Kind: agent.ModelReasoningEvent, Text: "thinking"}})
	check(agent.Delta{Kind: agent.ModelReasoningEvent, Text: "thinking"})
	manager.markActivity(current, agent.Update{Delta: &agent.Delta{Kind: agent.ModelMessageEvent, Text: "first"}})
	manager.markActivity(current, agent.Update{Delta: &agent.Delta{Kind: agent.ModelMessageEvent, Text: " part"}})
	check(agent.Delta{Kind: agent.ModelMessageEvent, Text: "first part"})
	manager.markActivity(current, agent.Update{Event: &agent.Event{Kind: agent.ModelMessageEvent, Text: "first part"}})
	check(agent.Delta{})
	manager.markActivity(current, agent.Update{Delta: &agent.Delta{Kind: agent.ModelMessageEvent, Text: "repeat"}})
	manager.resetLiveActivity(current)
	check(agent.Delta{})
}

func TestChildConversationShowsProseExactlyOnceAtTheJournalBoundary(t *testing.T) {
	directory := t.TempDir()
	current := &child{Name: "tame-adder", State: subagentrecord.Running}
	manager := &Manager{options: Options{Now: time.Now}, children: map[string]*child{current.Name: current}}
	writer, err := store.CreateNamed(directory, current.Name, store.Meta{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writer.Close() }()
	recorder := record.New(writer)
	write := func(event agent.Event) {
		t.Helper()
		if err := manager.recordUpdate(current, agent.Update{Event: &event}, recorder); err != nil {
			t.Fatal(err)
		}
	}
	write(agent.Event{Kind: agent.UserMessageEvent, Text: "Question"})
	for _, kind := range []agent.Kind{agent.ModelReasoningEvent, agent.ModelMessageEvent} {
		text := "content of " + string(kind)
		manager.markActivity(current, agent.Update{Delta: &agent.Delta{Kind: kind, Text: text}})
		check := func() {
			t.Helper()
			var count int
			delta, isRunning, err := manager.ReadConversation(current.Name, func() error {
				if current.conversationMutex.TryLock() {
					current.conversationMutex.Unlock()
					t.Fatal("the journal could change before the reader gets the current text")
				}
				stored, err := store.Read(directory, current.Name)
				if err != nil {
					return err
				}
				for _, event := range stored.Events {
					if event.Kind == kind && event.Text == text {
						count++
					}
				}
				return nil
			})
			if delta.Kind == kind && delta.Text == text {
				count++
			}
			if err != nil || !isRunning || count != 1 {
				t.Fatalf("got %d copies of %s, running %t, error %v", count, kind, isRunning, err)
			}
		}
		check()
		write(agent.Event{Kind: kind, Text: text})
		check()
	}
}
