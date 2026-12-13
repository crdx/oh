package preview

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/internal/app/painter"
	"crdx.org/oh/internal/app/portgrant"
	"crdx.org/oh/internal/app/store"
	"crdx.org/oh/internal/app/style"
	"crdx.org/oh/internal/app/taskrecord"
	"crdx.org/oh/internal/money"
	"crdx.org/oh/internal/util/strutil"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/session"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/toolbox/bash"
	"crdx.org/oh/pkg/toolbox/messageparent"
)

var updateGoldens = flag.Bool("update", false, "write what was drawn back to the golden files")

func conversation() []agent.Event {
	return []agent.Event{
		{Kind: agent.UserMessageEvent, Text: "why does the spinner stutter when a tool runs"},
		{Kind: agent.ModelReasoningEvent, Text: "Looking for where the spinner is drawn."},
		{Kind: agent.ModelMessageEvent, Text: "I'll have a look at how the spinner is drawn."},
		{
			Kind:      agent.ToolCallRequestEvent,
			ID:        "call-1",
			Name:      "grep",
			Arguments: `{"pattern":"spinner"}`,
			FallbackRendering: agent.FallbackRendering{
				Subject:  "spinner",
				Note:     "*.go",
				ReadOnly: true,
			},
		},
		{Kind: agent.ToolCallResultEvent, ID: "call-1", Name: "grep", Status: agent.SuccessStatus, Text: "1 line"},
		{
			Kind: agent.ModelMessageEvent,
			Text: "The spinner is redrawn on every beat, which is why it stutters while a tool holds the line.",
		},
		{Kind: agent.UserMessageEvent, Text: "rebuild whenever it changes"},
		respawningStart(),
		{Kind: agent.ToolCallResultEvent, ID: "call-2", Name: "bash", Status: agent.SuccessStatus, Text: "backgrounded (named \"watch\"); end your turn to wait"},
		respawnedRun(),
		{Kind: agent.UserMessageEvent, Text: "have two subagents look at it"},
		{
			Kind:      agent.ToolCallRequestEvent,
			ID:        "call-3",
			Name:      "subagent",
			Arguments: `{"action":"start","subagents":[{"prompt":"x","intent":"Reading the spinner"},{"prompt":"y","intent":"Timing the beat"}]}`,
			FallbackRendering: agent.FallbackRendering{
				RenderingKind: "subagent_start",
				Subject:       "2 subagents",
				Intent:        "Reading the spinner; Timing the beat",
				ReportsStatus: true,
			},
		},
		{
			Kind: agent.ToolCallResultEvent, ID: "call-3", Name: "subagent", Status: agent.SuccessStatus,
			Text: "started tame-adder, tame-alpaca; 2/5 subagents running",
		},
	}
}

func childConversation() []agent.Event {
	message := "The parser is in parse.go, beside the lexer it reads from. Should I check its tests too?"
	request := agent.Event{
		Kind:      agent.ToolCallRequestEvent,
		ID:        "call-1",
		Name:      messageparent.Name,
		Arguments: `{"message":"` + message + `"}`,
	}
	request.SetRendering(messageparent.Describe(messageparent.Args{Message: message}))
	return []agent.Event{
		{Kind: agent.UserMessageEvent, Text: "Find the parser"},
		request,
		{Kind: agent.ToolCallResultEvent, ID: "call-1", Name: messageparent.Name, Status: agent.SuccessStatus, Text: messageparent.Result},
		{Kind: agent.ModelMessageEvent, Text: "The parser is in parse.go."},
	}
}

func respawningStart() agent.Event {
	event := agent.Event{
		Kind:      agent.ToolCallRequestEvent,
		ID:        "call-2",
		Name:      "bash",
		Arguments: `{"command":"just watch","intent":"Rebuilding whenever it changes","background":true,"task_name":"watch","respawn":true}`,
	}
	rendering := bash.DescribeCommand("just watch")
	rendering.Intent = "Rebuilding whenever it changes"
	event.SetRendering(rendering)

	return event
}

func respawnedRun() agent.Event {
	startedAt := time.Date(2026, time.August, 23, 14, 32, 9, 0, time.UTC)

	return taskrecord.EndedEvent(tasks.Conclusion{
		Snapshot: tasks.Snapshot{
			Invocation: &tasks.Invocation{Arguments: `{"command":"just watch","intent":"Rebuilding whenever it changes"}`},
			ID:         "watch",
			ToolName:   "bash",
			State:      tasks.Done,
			StartedAt:  startedAt,
			EndedAt:    startedAt.Add(8 * time.Second),
			Run:        1,
			Output:     "built in 3s\n",
		},
	})
}

func forwardedPorts(t *testing.T) []agent.Event {
	t.Helper()

	var events []agent.Event
	var routes []portgrant.Route

	for _, port := range []uint16{8001, 8002, 8003} {
		routes = append(routes, portgrant.Route{Port: port})
		event, err := portgrant.ForwardChangeEvent("127.9.9.9", port, routes)
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, event)
	}

	return events
}

func contextExceeded() []agent.Event {
	return []agent.Event{
		{Kind: agent.UserMessageEvent, Text: "carry on with the refactor"},
		{
			Kind: agent.FailureEvent,
			Failure: &agent.Failure{
				Kind:       agent.HTTPStatusFailure,
				HTTPStatus: 400,
				Code:       "exceed_context_size_error",
				Message:    "request (264481 tokens) exceeds the available context size (262144 tokens)",
			},
		},
	}
}

func TestGoldenWhatAConversationLooksLikeBeforeItIsOpenedMatchesTheGolden(t *testing.T) {
	var drawn strings.Builder

	for _, room := range []int{100, 46} {
		fmt.Fprintf(&drawn, "=== %d columns ===\n", room)
		for _, row := range Draw(conversation(), painter.Tariff{}, nil, room) {
			fmt.Fprintln(&drawn, row)
		}
		fmt.Fprintf(&drawn, "=== %d columns, a subagent with a running call ===\n", room)
		child := &store.Session{Events: conversation()[:4]}
		for _, row := range DrawSession(child, nil, money.Dollar(), room, Options{IsRunning: true}) {
			fmt.Fprintln(&drawn, row)
		}
		fmt.Fprintf(&drawn, "=== %d columns, ports forwarded in a row ===\n", room)
		for _, row := range Draw(forwardedPorts(t), painter.Tariff{}, nil, room) {
			fmt.Fprintln(&drawn, row)
		}
		fmt.Fprintf(&drawn, "=== %d columns, the context window filled ===\n", room)
		for _, row := range Draw(contextExceeded(), painter.Tariff{}, nil, room) {
			fmt.Fprintln(&drawn, row)
		}
		fmt.Fprintf(&drawn, "=== %d columns, a subagent messaging its parent ===\n", room)
		for _, row := range Draw(childConversation(), painter.Tariff{}, nil, room) {
			fmt.Fprintln(&drawn, row)
		}
	}

	compareWithGolden(t, "conversation.ansi", strutil.VisibleEscapes(drawn.String()))
}

func TestGoldenAConversationOnEveryOtherBackgroundMatchesTheGolden(t *testing.T) {
	var drawn strings.Builder

	for _, background := range []style.Background{
		style.GreyDarkBackground,
		style.GreyLightBackground,
		style.LightBackground,
	} {
		restore := style.ReportBackground(background)
		fmt.Fprintf(&drawn, "=== %s, 100 columns ===\n", background)
		for _, row := range Draw(conversation(), painter.Tariff{}, nil, 100) {
			fmt.Fprintln(&drawn, row)
		}
		fmt.Fprintf(&drawn, "=== %s, 100 columns, the context window filled ===\n", background)
		for _, row := range Draw(contextExceeded(), painter.Tariff{}, nil, 100) {
			fmt.Fprintln(&drawn, row)
		}
		restore()
	}

	compareWithGolden(t, "conversation-backgrounds.ansi", strutil.VisibleEscapes(drawn.String()))
}

func storedConversation(t *testing.T, directory string) string {
	t.Helper()

	log, err := store.Create(directory, store.Meta{})
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range conversation() {
		if err := log.Event(event); err != nil {
			t.Fatal(err)
		}
	}
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}

	return log.Name()
}

func TestAStoredConversationIsReadFromItsJournal(t *testing.T) {
	directory := t.TempDir()
	name := storedConversation(t, directory)

	rows, err := Read(directory, name, nil, money.Dollar(), 100)
	if err != nil {
		t.Fatal(err)
	}

	if want := Draw(conversation(), painter.Tariff{}, nil, 100); !slices.Equal(rows, want) {
		t.Errorf("the stored conversation was read as %q, want %q", rows, want)
	}
}

func TestAnArchivedConversationIsReadWithoutBeingRestored(t *testing.T) {
	directory := t.TempDir()
	name := storedConversation(t, directory)
	if err := session.Archive(directory, name); err != nil {
		t.Fatal(err)
	}

	rows, err := Read(directory, name, nil, money.Dollar(), 100)
	if err != nil {
		t.Fatal(err)
	}

	if want := Draw(conversation(), painter.Tariff{}, nil, 100); !slices.Equal(rows, want) {
		t.Errorf("the archived conversation was read as %q, want %q", rows, want)
	}
	if !session.IsArchived(directory, name) {
		t.Error("expected reading an archived conversation to leave it archived")
	}
	if _, err := os.Stat(session.Dir(directory, name)); err == nil {
		t.Error("expected reading an archived conversation to unpack nothing")
	}
}

func TestAConversationThatWasNeverStoredIsReported(t *testing.T) {
	if _, err := Read(t.TempDir(), "tame-impala", nil, money.Dollar(), 100); err == nil {
		t.Error("expected a missing session to be reported")
	}
}

func TestANarrowTerminalIsGivenTheLeastRoomAConversationCanBeDrawnIn(t *testing.T) {
	narrow := Draw(conversation(), painter.Tariff{}, nil, 1)
	least := Draw(conversation(), painter.Tariff{}, nil, minimumRoom)

	if !slices.Equal(narrow, least) {
		t.Error("expected a terminal narrower than the minimum to be drawn at the minimum")
	}
}

func TestNothingStoredIsDrawnAsNoRows(t *testing.T) {
	if rows := Draw(nil, painter.Tariff{}, nil, 100); len(rows) != 0 {
		t.Errorf("expected nothing to be drawn, got %q", rows)
	}
}

func compareWithGolden(t *testing.T, name string, drawn string) {
	t.Helper()

	goldenPath := filepath.Join("testdata", name)

	if *updateGoldens {
		if err := os.MkdirAll(filepath.Dir(goldenPath), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(goldenPath, []byte(drawn), 0o600); err != nil {
			t.Fatal(err)
		}

		return
	}

	want, err := os.ReadFile(goldenPath) //nolint:gosec // fixed testdata path
	if err != nil {
		t.Fatal(err)
	}

	if drawn != string(want) {
		t.Errorf("the conversation differs from %s\n--- got ---\n%s--- want ---\n%s", goldenPath, drawn, want)
	}
}
