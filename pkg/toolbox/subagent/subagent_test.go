package subagent

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/internal/stop"
	"crdx.org/oh/pkg/tool"
)

type fakeManager struct {
	tasks       []Task
	names       []string
	sent        string
	message     string
	broadcastTo []string
}

func (self *fakeManager) Start(_ context.Context, _ string, tasks []Task) (string, error) {
	self.tasks = tasks
	return "started frugal-otter, frugal-heron", nil
}

func (self *fakeManager) Send(_ context.Context, name string, message string) (string, error) {
	self.sent, self.message = name, message
	return "sent to " + name, nil
}

func (self *fakeManager) Broadcast(_ context.Context, message string) ([]string, error) {
	self.message = message
	if self.broadcastTo != nil {
		return self.broadcastTo, nil
	}
	return []string{"frugal-otter", "frugal-heron"}, nil
}

func (self *fakeManager) DescribeStatus(names []string) (string, error) {
	self.names = names
	return "running", nil
}

func (self *fakeManager) CollectOutput(names []string) (string, error) {
	self.names = names
	return "result", nil
}

func (self *fakeManager) Stop(names []string) (string, error) {
	self.names = names
	return "stopped", nil
}

func (self *fakeManager) List() string { return "frugal-otter" }

func (self *fakeManager) DescribeModels() string { return "- anthropic/claude-haiku-5@high" }

func isGranted() bool { return true }

func TestACancelledSubagentRequestStopsBeforeTheManager(t *testing.T) {
	manager := &fakeManager{}
	call, err := New(manager, isGranted).Parse(`{"action":"status"}`)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(stop.Because("user pressed escape"))

	_, err = call.Exec(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want a cancellation", err)
	}
	if want := "The tool call did not run (user pressed escape)"; err.Error() != want {
		t.Errorf("got %q, want %q", err, want)
	}
	if manager.names != nil {
		t.Errorf("the manager received names after cancellation: %v", manager.names)
	}
}

func TestEveryActionIsRefusedWithoutSubagentAccess(t *testing.T) {
	for _, arguments := range []string{
		`{"action":"start","intent":"Sharing the work out","subagents":[{"model":"anthropic/claude-opus-5","prompt":"x","intent":"Doing x"}]}`,
		`{"action":"send","name":"frugal-otter","message":"hello"}`,
		`{"action":"status"}`,
		`{"action":"output"}`,
		`{"action":"stop"}`,
		`{"action":"list"}`,
		`{"action":"models"}`,
	} {
		manager := &fakeManager{}
		call, err := New(manager, func() bool { return false }).Parse(arguments)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := call.Exec(t.Context()); !errors.Is(err, ErrWithheld) {
			t.Errorf("%s: got %v, want %v", arguments, err, ErrWithheld)
		}
		if manager.tasks != nil || manager.names != nil || manager.message != "" {
			t.Errorf("%s: the manager was reached", arguments)
		}
	}
}

func TestStartTakesIndependentObjectPrompts(t *testing.T) {
	manager := &fakeManager{}
	built := New(manager, isGranted)
	schema, err := json.Marshal(built.GetSchema())
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{`"prompt"`, `"required":["model","prompt","intent"]`, `"additionalProperties":false`} {
		if !strings.Contains(string(schema), required) {
			t.Errorf("schema %s omits %s", schema, required)
		}
	}
	parsed, err := built.Parse(`{"action":"start","intent":"Sharing the work out","system_prompt":"review independently","subagents":[{"model":"anthropic/claude-opus-5","prompt":"same","intent":"reviewing the same thing"},{"model":"anthropic/claude-opus-5","prompt":"same","intent":"Reviewing it again","workspace":"/tmp/job"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	result, err := parsed.Exec(context.Background())
	if err != nil || result.Output != "started frugal-otter, frugal-heron" || len(manager.tasks) != 2 {
		t.Fatalf("got %+v, %v, tasks=%+v", result, err, manager.tasks)
	}
	if manager.tasks[0].Workspace != "" || manager.tasks[1].Workspace != "/tmp/job" {
		t.Errorf("workspaces were not handed on: %+v", manager.tasks)
	}
	if manager.tasks[0].Intent != "Reviewing the same thing" {
		t.Errorf("an intent was handed on as %q, not spoken", manager.tasks[0].Intent)
	}
}

func TestATaskNamedByTheModelHandsOnItsAlias(t *testing.T) {
	manager := &fakeManager{}
	parsed, err := New(manager, isGranted).Parse(`{"action":"start","intent":"Sharing the work out","subagents":[{"name":" core ","model":"anthropic/claude-opus-5","prompt":"x","intent":"Doing x"},{"model":"anthropic/claude-opus-5","prompt":"y","intent":"Doing y"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parsed.Exec(t.Context()); err != nil {
		t.Fatal(err)
	}
	if manager.tasks[0].Alias != "core" || manager.tasks[1].Alias != "" {
		t.Errorf("aliases were handed on as %q and %q", manager.tasks[0].Alias, manager.tasks[1].Alias)
	}
}

func TestNamesSelectAgentsAndNoNamesMeansAll(t *testing.T) {
	manager := &fakeManager{}
	built := New(manager, isGranted)
	for _, input := range []string{
		`{"action":"status","names":["frugal-otter"]}`,
		`{"action":"output","names":["frugal-otter"]}`,
		`{"action":"stop","names":["frugal-otter"]}`,
	} {
		manager.names = nil
		parsed, err := built.Parse(input)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parsed.Exec(context.Background()); err != nil || len(manager.names) != 1 || manager.names[0] != "frugal-otter" {
			t.Errorf("%s reached the manager as %v, %v", input, manager.names, err)
		}
	}
	parsed, err := built.Parse(`{"action":"status"}`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parsed.Exec(context.Background()); err != nil || manager.names != nil {
		t.Errorf("asking after no names did not mean all of them: %v, %v", manager.names, err)
	}
}

func TestSendResumesAFinishedAgent(t *testing.T) {
	manager := &fakeManager{}
	built := New(manager, isGranted)
	parsed, err := built.Parse(`{"action":"send","name":"frugal-otter","message":"now check the tests"}`)
	if err != nil {
		t.Fatal(err)
	}
	result, err := parsed.Exec(context.Background())
	if err != nil || result.Output != "sent to frugal-otter" || manager.message != "now check the tests" {
		t.Fatalf("got %+v, %v, %+v", result, err, manager)
	}
}

func TestSendWithoutANameReachesEveryRunningAgent(t *testing.T) {
	manager := &fakeManager{}
	built := New(manager, isGranted)
	parsed, err := built.Parse(`{"action":"send","message":"stop guessing"}`)
	if err != nil {
		t.Fatal(err)
	}
	if rendering := parsed.GetRendering(); rendering.Subject != "all" || rendering.Mentions != nil {
		t.Errorf("a broadcast was drawn as %+v", rendering)
	}
	result, err := parsed.Exec(context.Background())
	if err != nil || manager.message != "stop guessing" || manager.sent != "" {
		t.Fatalf("got %+v, %v, %+v", result, err, manager)
	}
	if want := "queued for frugal-otter and frugal-heron"; result.Output != want {
		t.Errorf("a broadcast came back %q, want %q", result.Output, want)
	}
}

func TestABroadcastNamesItsRecipientsAsProse(t *testing.T) {
	for _, test := range []struct {
		recipients []string
		want       string
	}{
		{[]string{"frugal-otter"}, "queued for frugal-otter"},
		{[]string{"frugal-otter", "frugal-heron"}, "queued for frugal-otter and frugal-heron"},
		{[]string{"frugal-otter", "frugal-heron", "frugal-stoat"}, "queued for frugal-otter, frugal-heron and frugal-stoat"},
	} {
		parsed, err := New(&fakeManager{broadcastTo: test.recipients}, isGranted).Parse(`{"action":"send","message":"stop guessing"}`)
		if err != nil {
			t.Fatal(err)
		}
		result, err := parsed.Exec(context.Background())
		if err != nil || result.Output != test.want {
			t.Errorf("a broadcast to %v came back %q, %v, want %q", test.recipients, result.Output, err, test.want)
		}
	}
}

func TestTheDescriptionLeavesTheLimitToStartSinceItCanChange(t *testing.T) {
	description := New(&fakeManager{}, isGranted).GetDescription()
	if regexp.MustCompile(`\d`).MatchString(description) || !strings.Contains(description, "start says how many are running against the limit") {
		t.Errorf("the description freezes a limit that can change, or hides where to find it: %q", description)
	}
}

func TestInvalidChildArgumentsAreRefused(t *testing.T) {
	built := New(&fakeManager{}, isGranted)
	for _, input := range []string{
		`{"action":"start","intent":"Sharing the work out","subagents":[{"model":"anthropic/claude-opus-5","prompt":""}]}`,
		`{"action":"start","intent":"Sharing the work out","subagents":[{"model":"anthropic/claude-opus-5","prompt":"x"}]}`,
		`{"action":"start","intent":"Sharing the work out","subagents":[{"model":"anthropic/claude-opus-5","prompt":"x","intent":" "}]}`,
		`{"action":"status","wait_seconds":5}`,
		`{"action":"start","intent":"Sharing the work out","subagents":[{"prompt":"x","intent":"Doing x"}]}`,
		`{"action":"start","intent":"Sharing the work out","subagents":[{"model":" ","prompt":"x","intent":"Doing x"}]}`,
		`{"action":"status","names":["frugal-otter"],"subagents":[{"model":"anthropic/claude-opus-5","prompt":"x"}]}`,
		`{"action":"send","name":"frugal-otter"}`,
		`{"action":"send","message":" "}`,
		`{"action":"start","intent":"Sharing the work out","names":["frugal-otter"],"subagents":[{"model":"anthropic/claude-opus-5","prompt":"x"}]}`,
		`{"action":"list","names":["frugal-otter"]}`,
		`{"action":"wait","name":"frugal-otter"}`,
		`{"action":"wait"}`,
		`{"action":"start","intent":"Sharing the work out","subagents":[{"model":"anthropic/claude-opus-5","prompt":"x","intent":"Doing x","name":"core"},{"model":"anthropic/claude-opus-5","prompt":"y","intent":"Doing y","name":" core "}]}`,
		`{"action":"start","intent":"Sharing the work out","subagents":[{"model":"anthropic/claude-opus-5","prompt":"x","intent":"Doing x","label":"core"}]}`,
	} {
		if _, err := built.Parse(input); err == nil {
			t.Errorf("accepted %s", input)
		}
	}
	if _, err := tool.ParseUnder(built, built.GetSchema(), `{"action":"list"}`); err != nil {
		t.Fatal(err)
	}
}

func TestEveryCallNamingSubagentsMentionsThem(t *testing.T) {
	built := New(&fakeManager{}, isGranted)
	for input, want := range map[string][]string{
		`{"action":"status","names":["frugal-otter","frugal-heron"]}`: {"subagent:frugal-otter", "subagent:frugal-heron"},
		`{"action":"output","names":["frugal-heron"]}`:                {"subagent:frugal-heron"},
		`{"action":"stop","names":["frugal-otter"]}`:                  {"subagent:frugal-otter"},
		`{"action":"send","name":"frugal-otter","message":"x"}`:       {"subagent:frugal-otter"},
		`{"action":"list"}`: nil,
	} {
		parsed, err := built.Parse(input)
		if err != nil {
			t.Fatal(err)
		}
		if got := parsed.GetRendering().Mentions; !slices.Equal(got, want) {
			t.Errorf("%s mentioned %v, want %v", input, got, want)
		}
	}
	single, err := built.Parse(`{"action":"start","intent":"Sharing the work out","subagents":[{"model":"anthropic/claude-opus-5","prompt":"x","intent":"reading the parser"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if intent := single.GetRendering().Intent; intent != "Sharing the work out" {
		t.Errorf("a single spawn intended %q, want the intent of the start", intent)
	}
	several, err := built.Parse(`{"action":"start","intent":"Sharing the work out","subagents":[{"model":"anthropic/claude-opus-5","prompt":"x","intent":"Reading"},{"model":"anthropic/claude-opus-5","prompt":"y","intent":"Writing"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if intent := several.GetRendering().Intent; intent != "Sharing the work out" {
		t.Errorf("a spawn of several intended %q, want the intent of the start", intent)
	}
}

func TestAStartRowShowsSelectionsApartFromItsIntent(t *testing.T) {
	built := New(&fakeManager{}, isGranted)
	for _, test := range []struct {
		input   string
		subject string
	}{
		{
			`{"action":"start","intent":"sharing the work out","subagents":[{"model":"anthropic/claude-opus-5","prompt":"x","intent":"reading the readme"},{"model":"anthropic/claude-opus-5","prompt":"y","intent":"Finding the parser"}]}`,
			"2 subagents · 2× anthropic/claude-opus-5",
		},
		{`{"action":"start","intent":"Sharing the work out","subagents":[{"model":"anthropic/claude-opus-5","prompt":"x","intent":"Reading the readme"}]}`, "subagent · anthropic/claude-opus-5"},
	} {
		parsed, err := built.Parse(test.input)
		if err != nil {
			t.Fatal(err)
		}
		rendering := parsed.GetRendering()
		if rendering.Subject != test.subject || rendering.Intent != "Sharing the work out" || rendering.Qualifier != "" {
			t.Errorf("a start drew %q, intent %q, qualified %q", rendering.Subject, rendering.Intent, rendering.Qualifier)
		}
	}
}

func TestAStartMustSayWhatItIsFor(t *testing.T) {
	built := New(&fakeManager{}, isGranted)
	for _, input := range []string{
		`{"action":"start","subagents":[{"model":"anthropic/claude-opus-5","prompt":"x","intent":"Doing x"}]}`,
		`{"action":"start","intent":"  ","subagents":[{"model":"anthropic/claude-opus-5","prompt":"x","intent":"Doing x"}]}`,
	} {
		if _, err := built.Parse(input); err == nil || err.Error() != "start requires a nonempty intent" {
			t.Errorf("%s gave %v, want the start refused for its missing intent", input, err)
		}
	}
	if _, err := built.Parse(`{"action":"status","intent":"Checking on everyone"}`); err == nil {
		t.Error("an intent was accepted on a call that starts nothing")
	}

	recorded, isRendered := built.Render(`{"action":"start","subagents":[{"model":"anthropic/claude-opus-5","prompt":"x","intent":"Doing x"},{"model":"anthropic/claude-opus-5","prompt":"y","intent":"Doing y"}]}`)
	if !isRendered || recorded.Subject != "2 subagents · 2× anthropic/claude-opus-5" || recorded.Intent != "" {
		t.Errorf("a start recorded before it took an intent drew %#v (%t), want its subject and no intent", recorded, isRendered)
	}
}

func TestOnlyActionsThatAnswerWithAStatusReportOne(t *testing.T) {
	for _, action := range []string{Start, Send, Status, Stop, Output, List, Models} {
		doesReportStatus := slices.Contains([]string{Start, Send, Status, Stop}, action)
		if got := Describe(Args{Action: action}).ReportsStatus; got != doesReportStatus {
			t.Errorf("%s reports a status: %v, want %v", action, got, doesReportStatus)
		}
	}
}

func TestModelsListsValidSelectionsWithoutNamingAChild(t *testing.T) {
	parsed, err := New(&fakeManager{}, isGranted).Parse(`{"action":"models"}`)
	if err != nil {
		t.Fatal(err)
	}
	result, err := parsed.Exec(t.Context())
	if err != nil || result.Output != "- anthropic/claude-haiku-5@high" {
		t.Fatalf("models returned %+v, %v", result, err)
	}
	if rendering := parsed.GetRendering(); rendering.Subject != "models" || rendering.ReportsStatus || len(rendering.Mentions) != 0 {
		t.Errorf("models rendered as %+v", rendering)
	}
}

func TestTheDescriptionAsksForAListedSelectionRatherThanProviderExceptions(t *testing.T) {
	description := New(&fakeManager{}, isGranted).GetDescription()
	if !strings.Contains(description, "exactly as listed") || strings.Contains(description, "+fast") || strings.Contains(description, "ollama") {
		t.Errorf("the description does not explain just the valid selection format: %s", description)
	}
}

func TestABatchedStartShowsEveryChosenSelection(t *testing.T) {
	rendering := Describe(Args{
		Action: Start,
		Intent: "sharing the review out",
		Subagents: []Task{
			{Model: "codex/gpt-6-luna@low", Intent: "Reviewing the parser"},
			{Model: "opencode-go/step-5-preview-free@high", Intent: "Checking the tests"},
		},
	})
	want := "2 subagents · codex/gpt-6-luna@low, opencode-go/step-5-preview-free@high"
	if rendering.Subject != want {
		t.Errorf("batch rendered %q, want %q", rendering.Subject, want)
	}
	if rendering.Intent != "Sharing the review out" {
		t.Errorf("batch intended %q", rendering.Intent)
	}
}

func TestABatchedStartCountsRepeatedSelectionsInFirstChosenOrder(t *testing.T) {
	rendering := Describe(Args{
		Action: Start,
		Subagents: []Task{
			{Model: "opencode-go/beam-free@high"},
			{Model: "opencode-go/longcat-2.5-preview-free"},
			{Model: "opencode-go/beam-free@xhigh"},
			{Model: "opencode-go/longcat-2.5-preview-free"},
			{Model: "opencode-go/beam-free@high"},
			{},
			{Model: "opencode-go/longcat-2.5-preview-free"},
		},
	})
	want := "7 subagents · 2× opencode-go/beam-free@high, 3× opencode-go/longcat-2.5-preview-free, opencode-go/beam-free@xhigh"
	if rendering.Subject != want {
		t.Errorf("batch rendered %q, want %q", rendering.Subject, want)
	}
}
