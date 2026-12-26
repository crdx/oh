package toolset

import (
	"context"
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/pkg/tool"
)

type fakeArgs struct {
	Path string `json:"path"`
}

func namedTool(name string) tool.Tool {
	return tool.Implement(
		tool.Definition{
			Name:        name,
			Description: "",
			Schema:      tool.Schema{tool.DeclareString("path", "file")},
		},
		func(args fakeArgs) tool.CallRendering {
			return tool.CallRendering{Subject: args.Path, Qualifier: ""}
		},
	).RunPlain(func(context.Context, fakeArgs) (string, error) {
		return "", nil
	})
}

func namesOf(tools []tool.Tool) []string {
	names := make([]string, 0, len(tools))
	for _, enabledTool := range tools {
		names = append(names, enabledTool.GetName())
	}

	return names
}

func TestOnlyNamedToolsAreEnabled(t *testing.T) {
	availableTools := []tool.Tool{namedTool("read"), namedTool("grep"), namedTool("write")}

	allTools, err := Reduce(availableTools, nil)
	if err != nil || len(allTools) != len(availableTools) {
		t.Fatalf("expected every tool by default, got %v, %v", allTools, err)
	}

	enabledTools, err := Reduce(availableTools, []string{"write", "read", "read"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if names := namesOf(enabledTools); !slices.Equal(names, []string{"read", "write"}) {
		t.Errorf("expected read and write in canonical order, got %v", names)
	}

	if _, err := Reduce(availableTools, []string{"gone"}); err == nil {
		t.Error("expected an unavailable tool to be rejected")
	}
}

func TestEveryUnavailableToolIsNamedAtOnce(t *testing.T) {
	availableTools := []tool.Tool{namedTool("read")}

	_, err := Reduce(availableTools, []string{"gone", "read", "missing"})
	if err == nil || !strings.Contains(err.Error(), "tools not available: gone, missing") {
		t.Fatalf("expected both to be named, got %v", err)
	}
}

func TestTheToolsOfAConversationCanBeNamedAndReducedBackToThemselves(t *testing.T) {
	offered := []tool.Tool{namedTool("Read"), namedTool("Bash"), namedTool("task")}

	names := ListNames(offered)
	if !slices.Equal(names, []string{"Read", "Bash", "task"}) {
		t.Fatalf("got %v", names)
	}

	restored, err := Reduce(offered, names)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(ListNames(restored), names) {
		t.Errorf("got %v, want %v", ListNames(restored), names)
	}
}

func TestAConversationOpensWithoutTheToolsThatHaveGoneAway(t *testing.T) {
	held := ListNames([]tool.Tool{namedTool("Read"), namedTool("task"), namedTool("Bash")})

	present, absent := Partition([]tool.Tool{namedTool("Read"), namedTool("Bash")}, held)
	if !slices.Equal(present, []string{"Read", "Bash"}) {
		t.Errorf("got %v", present)
	}
	if !slices.Equal(absent, []string{"task"}) {
		t.Errorf("got %v", absent)
	}

	if _, err := Reduce([]tool.Tool{namedTool("Read"), namedTool("Bash")}, present); err != nil {
		t.Fatal(err)
	}
}

func TestFrozenToolsKeepTheirOrderAndBindCompatibleImplementations(t *testing.T) {
	readTool := namedTool("read")
	bashTool := namedTool("bash")
	changedTool := namedTool("changed")
	snapshots := []tool.Snapshot{
		tool.TakeSnapshot(bashTool),
		tool.TakeSnapshot(namedTool("gone")),
		tool.TakeSnapshot(readTool),
		tool.TakeSnapshot(changedTool),
	}
	readTool = tool.Implement(
		tool.Definition{Name: "read", Description: "changed", Schema: readTool.GetSchema()},
		func(fakeArgs) tool.CallRendering { return tool.CallRendering{} },
	).RunPlain(func(context.Context, fakeArgs) (string, error) { return "current", nil })
	changedTool = tool.Implement(
		tool.Describe(changedTool),
		func(fakeArgs) tool.CallRendering { return tool.CallRendering{} },
	).DeclareRevision("2").RunPlain(func(context.Context, fakeArgs) (string, error) { return "", nil })

	restored := Restore([]tool.Tool{readTool, bashTool, changedTool}, snapshots, nil)
	if got := namesOf(restored.OfferedTools); !slices.Equal(got, []string{"bash", "gone", "read", "changed"}) {
		t.Errorf("got offered order %v", got)
	}
	if !slices.Equal(restored.CompatibleNames, []string{"bash", "read"}) {
		t.Errorf("got compatible tools %v", restored.CompatibleNames)
	}
	if restored.Availability["bash"] != ToolAvailable ||
		restored.Availability["gone"] != ToolMissing ||
		restored.Availability["read"] != ToolAvailable ||
		restored.Availability["changed"] != ToolChanged {
		t.Errorf("got availability %#v", restored.Availability)
	}
	if restored.OfferedTools[2].GetDescription() != "" {
		t.Errorf("the frozen description changed to %q", restored.OfferedTools[2].GetDescription())
	}
	if got := restored.VersionChanges["changed"]; got.From != "1" || got.To != "2" {
		t.Errorf("got version change %#v", got)
	}

	readCall, err := restored.RegisteredTools[2].Parse(`{"path":"x"}`)
	if err != nil {
		t.Fatal(err)
	}
	if result, err := readCall.Exec(t.Context()); err != nil || result.Output != "current" {
		t.Errorf("got result %#v and error %v", result, err)
	}

	for _, restoredTool := range []tool.Tool{restored.RegisteredTools[1], restored.RegisteredTools[3]} {
		call, err := restoredTool.Parse(`{"path":"x"}`)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := call.Exec(t.Context()); err == nil || !strings.Contains(err.Error(), "disabled") {
			t.Errorf("%s got %v", restoredTool.GetName(), err)
		}
	}
}

func TestEveryToolStillThereIsKeptInTheOrderItWasHeld(t *testing.T) {
	held := ListNames([]tool.Tool{namedTool("Read"), namedTool("Bash")})

	present, absent := Partition([]tool.Tool{namedTool("Bash"), namedTool("Read")}, held)
	if !slices.Equal(present, held) || absent != nil {
		t.Errorf("got %v and %v, want %v and nothing", present, absent, held)
	}
}

func TestAToolRetiredUnderItsOldNameStaysOnTheWireAndIsRefused(t *testing.T) {
	snapshots := []tool.Snapshot{tool.TakeSnapshot(namedTool("expose")), tool.TakeSnapshot(namedTool("read"))}

	restored := Restore([]tool.Tool{namedTool("read"), namedTool("forward")}, snapshots, nil)

	if got := namesOf(restored.OfferedTools); !slices.Equal(got, []string{"expose", "read"}) {
		t.Errorf("got offered tools %v, want the frozen set and nothing new", got)
	}
	if restored.Availability["expose"] != ToolMissing || restored.Availability["read"] != ToolAvailable {
		t.Errorf("got availability %#v", restored.Availability)
	}
	if _, isOffered := restored.Availability["forward"]; isOffered {
		t.Error("a tool the session never froze was offered")
	}
	if !tool.IsUnavailable(restored.OfferedTools[0]) {
		t.Error("the retired tool can still be run")
	}

	event, err := BuildAvailabilityChangeEvent(Availability{"expose": ToolAvailable}, restored.Availability)
	if err != nil {
		t.Fatal(err)
	}
	notices, isSaid := FormatAvailabilityNotices(event)
	if !isSaid || !strings.Contains(strings.Join(notices, " "), "expose") {
		t.Errorf("got notices %q and %t, want the model told the tool is gone", notices, isSaid)
	}
}

func TestAHeadlessSessionKeepsOnlyTheToolsThatWorkAlone(t *testing.T) {
	var tools []tool.Tool
	for _, name := range []string{"read", "task", "bash", "title", "weather", "edit", "forward", "subagent", "wait"} {
		tools = append(tools, namedTool(name))
	}

	if got := ListNames(FilterHeadless(tools)); !slices.Equal(got, []string{"read", "bash", "edit"}) {
		t.Errorf("a headless session kept %v", got)
	}
}

func TestAHeadlessSessionRefusesEveryToolOutsideItsOwnOnce(t *testing.T) {
	if err := RefuseOutsideHeadless(HeadlessTools); err != nil {
		t.Errorf("refused its own tools: %v", err)
	}
	err := RefuseOutsideHeadless([]string{"read", "task", "weather", "task"})
	if err == nil || !strings.HasSuffix(err.Error(), "so it cannot offer task, weather") {
		t.Errorf("got %v, want task and weather refused once each", err)
	}
}

func TestAToolWithheldFromAHeadlessSessionIsToldAsWithheldAndComesBackLater(t *testing.T) {
	snapshots := []tool.Snapshot{tool.TakeSnapshot(namedTool("read")), tool.TakeSnapshot(namedTool("task"))}

	restored := Restore([]tool.Tool{namedTool("read")}, snapshots, []string{"task"})
	if restored.Availability["task"] != ToolWithheld || restored.Availability["read"] != ToolAvailable {
		t.Fatalf("got availability %#v", restored.Availability)
	}
	call, err := restored.OfferedTools[1].Parse(`{"path":"x"}`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := call.Exec(t.Context()); err == nil || !strings.Contains(err.Error(), "disabled while this session is headless") {
		t.Errorf("a withheld call failed with %v", err)
	}

	for known, want := range map[ToolStatus]string{
		ToolAvailable: "The `task` tool needs somebody there, so it is disabled while this session is headless.",
		ToolWithheld:  "",
	} {
		event, err := BuildAvailabilityChangeEvent(Availability{"read": ToolAvailable, "task": known}, restored.Availability)
		if err != nil {
			t.Fatal(err)
		}
		notices, _ := FormatAvailabilityNotices(event)
		if got := strings.Join(notices, " "); got != want {
			t.Errorf("from %s the model was told %q, want %q", known, got, want)
		}
	}

	event, err := BuildAvailabilityChangeEvent(restored.Availability, Availability{"read": ToolAvailable, "task": ToolAvailable})
	if err != nil {
		t.Fatal(err)
	}
	if notices, _ := FormatAvailabilityNotices(event); !slices.Equal(notices, []string{"The `task` tool is available again."}) {
		t.Errorf("an interactive resume told the model %q", notices)
	}
}

func TestOnlyToolsOutsideAHeadlessSessionAreWithheld(t *testing.T) {
	tools := []tool.Tool{namedTool("read"), namedTool("task"), namedTool("bash"), namedTool("title")}
	if got := ListWithheldFromHeadless(tools); !slices.Equal(got, []string{"task", "title"}) {
		t.Errorf("got %v", got)
	}
}
