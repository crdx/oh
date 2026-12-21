package painter

import (
	"bytes"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/call"
	"crdx.org/oh/internal/app/dynamic"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/ui/style"
)

func drawnTaskCalls(t *testing.T, introductions *Introductions, events ...agent.Event) string {
	t.Helper()

	var screenOutput bytes.Buffer
	screen := output.NewTerminalOfSize(&screenOutput, 100, 24).AppendOnly()
	paint := New(screen, false, nil, nil, output.StreamingModeLine)
	if introductions != nil {
		paint.RememberIntroductionsIn(introductions)
	}
	for _, event := range events {
		paint.DrawEvent(event)
	}
	paint.Close(dynamic.Cancelled)
	screen.End()

	return screenOutput.String()
}

func taskStart(id string, intent string) agent.Event {
	return agent.Event{
		Kind:          agent.ToolCallRequestEvent,
		ID:            id,
		Name:          "bash",
		RenderingKind: "bash",
		Subject:       "just build",
		Intent:        intent,
	}
}

func taskCall(id string, kind string, name string) agent.Event {
	return agent.Event{
		Kind:          agent.ToolCallRequestEvent,
		ID:            id,
		Name:          "task",
		RenderingKind: kind,
		Subject:       name,
		Mentions:      []string{name},
	}
}

func stockIntentOf(event agent.Event) string {
	return call.LabelFor(event, nil, nil).StockIntent
}

func settledCall(id string) agent.Event {
	return agent.Event{Kind: agent.ToolCallResultEvent, ID: id, Name: "task", Status: agent.SuccessStatus}
}

func ranAsTask(id string, taskName string) agent.Event {
	return agent.Event{Kind: agent.ToolCallResultEvent, ID: id, Name: "bash", Status: agent.SuccessStatus, Task: taskName}
}

func TestACallNamingATaskLeadsWithItsIntent(t *testing.T) {
	painted := drawnTaskCalls(t, nil,
		taskStart("1", "Serving the documentation locally"), ranAsTask("1", "docs"),
		taskCall("2", "task_status", "docs"), settledCall("2"),
		taskCall("3", "task_status", "other"), settledCall("3"),
	)
	drawn := style.Plain(painted)

	if !strings.Contains(painted, style.Reasoning("Serving the documentation locally")+" ") {
		t.Errorf("painted %q, want the intent drawn like reasoning ahead of the call", painted)
	}
	if !strings.Contains(drawn, "Serving the documentation locally status docs") {
		t.Errorf("drew %q, want the task's intent ahead of the call naming it", drawn)
	}
	if !strings.Contains(drawn, "\n"+stockIntentOf(taskCall("3", "task_status", "other"))+" status other") {
		t.Errorf("drew %q, want the stock intent for a task nobody started", drawn)
	}
}

func TestACallIsIntroducedUnderTheNameItsTaskWasGiven(t *testing.T) {
	drawn := style.Plain(drawnTaskCalls(t, nil,
		taskStart("1", "Serving the documentation locally"), ranAsTask("1", "docs"),
		taskStart("2", "Building every package"), ranAsTask("2", "bash-7"),
		taskStart("3", "Serving the docs on a new port"), ranAsTask("3", "docs-1"),
		taskCall("4", "task_output", "bash-7"), settledCall("4"),
		taskCall("5", "task_output", "docs-1"), settledCall("5"),
		taskCall("6", "task_output", "docs"), settledCall("6"),
	))

	for _, want := range []string{
		"Building every package cat bash-7",
		"Serving the docs on a new port cat docs-1",
		"Serving the documentation locally cat docs",
	} {
		if !strings.Contains(drawn, want) {
			t.Errorf("drew %q, want it to hold %q", drawn, want)
		}
	}
}

func TestACallThatRanAsNoTaskIntroducesNothing(t *testing.T) {
	drawn := style.Plain(drawnTaskCalls(t, nil,
		taskStart("1", "Serving the documentation locally"), settledCall("1"),
		taskCall("2", "task_status", "docs"), settledCall("2"),
	))

	if !strings.Contains(drawn, "\n"+stockIntentOf(taskCall("2", "task_status", "docs"))+" status docs") {
		t.Errorf("drew %q, want the stock intent for a name no result gave a task", drawn)
	}
}

func TestALeadingIntentComesFromTheRunBeforeIt(t *testing.T) {
	drawn := style.Plain(drawnTaskCalls(t, nil,
		taskStart("1", "Serving the documentation locally"), ranAsTask("1", "docs"),
		taskCall("2", "task_status", "docs"), settledCall("2"),
		taskStart("3", "Serving the docs on a new port"), ranAsTask("3", "docs"),
		taskCall("4", "task_stop", "docs"), settledCall("4"),
	))

	for _, want := range []string{
		"Serving the documentation locally status docs",
		"Serving the docs on a new port stop docs",
	} {
		if !strings.Contains(drawn, want) {
			t.Errorf("drew %q, want it to hold %q", drawn, want)
		}
	}
}

func TestATaskStartedInAnEarlierTurnIsStillRemembered(t *testing.T) {
	introductions := NewIntroductions()
	drawnTaskCalls(t, introductions, taskStart("1", "Serving the documentation locally"), ranAsTask("1", "docs"))

	drawn := style.Plain(drawnTaskCalls(t, introductions, taskCall("2", "task_status", "docs"), settledCall("2")))
	if !strings.Contains(drawn, "Serving the documentation locally status docs") {
		t.Errorf("drew %q, want the earlier turn's intent", drawn)
	}

	introductions.Forget()
	if drawn := style.Plain(drawnTaskCalls(t, introductions, taskCall("3", "task_status", "docs"), settledCall("3"))); strings.Contains(drawn, "Serving") {
		t.Errorf("drew %q after forgetting, want no intent", drawn)
	}
}

func TestACallNamingATaskStartedInItsOwnRoundLeadsWithItsIntent(t *testing.T) {
	for name, results := range map[string][]agent.Event{
		"the task is named first":  {ranAsTask("1", "docs"), settledCall("2")},
		"the task is named second": {settledCall("2"), ranAsTask("1", "docs")},
	} {
		t.Run(name, func(t *testing.T) {
			events := append(
				[]agent.Event{taskStart("1", "Serving the documentation locally"), taskCall("2", "task_status", "docs")},
				results...,
			)
			drawn := style.Plain(drawnTaskCalls(t, nil, events...))

			if !strings.Contains(drawn, "Serving the documentation locally status docs") {
				t.Errorf("drew %q, want the intent of the task started beside the call", drawn)
			}
		})
	}
}

func TestACallNamingATaskStartedAgainInItsOwnRoundLeadsWithTheNewIntent(t *testing.T) {
	drawn := style.Plain(drawnTaskCalls(t, nil,
		taskStart("1", "Serving the documentation locally"), ranAsTask("1", "docs"),
		taskStart("2", "Serving the docs on a new port"), taskCall("3", "task_status", "docs"),
		ranAsTask("2", "docs"), settledCall("3"),
	))

	if !strings.Contains(drawn, "Serving the docs on a new port status docs") {
		t.Errorf("drew %q, want the intent of the run started beside the call", drawn)
	}
	if strings.Contains(drawn, "Serving the documentation locally status docs") {
		t.Errorf("drew %q, want no intent left over from the earlier run", drawn)
	}
}

func TestACallNamingATaskStartedBesideItThatNeverRanKeepsTheEarlierIntent(t *testing.T) {
	drawn := style.Plain(drawnTaskCalls(t, nil,
		taskStart("1", "Serving the documentation locally"), ranAsTask("1", "docs"),
		taskStart("2", "Serving the docs on a new port"), taskCall("3", "task_status", "docs"),
		settledCall("2"), settledCall("3"),
	))

	if !strings.Contains(drawn, "Serving the documentation locally status docs") {
		t.Errorf("drew %q, want the intent of the task that still holds the name", drawn)
	}
}

func TestACallNamingATaskBeforeItIsStartedAgainKeepsTheEarlierIntent(t *testing.T) {
	for name, results := range map[string][]agent.Event{
		"the new run is named first":  {ranAsTask("3", "docs"), settledCall("2")},
		"the new run is named second": {settledCall("2"), ranAsTask("3", "docs")},
	} {
		t.Run(name, func(t *testing.T) {
			events := append(
				[]agent.Event{
					taskStart("1", "Serving the documentation locally"), ranAsTask("1", "docs"),
					taskCall("2", "task_stop", "docs"), taskStart("3", "Serving the docs on a new port"),
				},
				results...,
			)
			drawn := style.Plain(drawnTaskCalls(t, nil, events...))

			if !strings.Contains(drawn, "Serving the documentation locally stop docs") {
				t.Errorf("drew %q, want the intent of the run the call stopped", drawn)
			}
		})
	}
}
