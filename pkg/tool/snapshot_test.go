package tool_test

import (
	"context"
	"strings"
	"testing"

	"crdx.org/oh/pkg/tool"
)

func revisionedWeather(revision string, description string, schema tool.Schema) tool.Tool {
	return tool.Implement(
		tool.Definition{Name: "weather", Description: description, Schema: schema},
		func(struct{}) tool.CallRendering { return tool.CallRendering{} },
	).DeclareRevision(revision).RunPlain(func(context.Context, struct{}) (string, error) {
		return "sunny", nil
	})
}

func TestCompatibilityIsDeclaredByTheRevision(t *testing.T) {
	original := revisionedWeather("2", "report weather", tool.Schema{tool.DeclareString("city", "the city")})
	snapshot := tool.TakeSnapshot(original)

	for name, candidate := range map[string]tool.Tool{
		"same":        revisionedWeather("2", "report weather", tool.Schema{tool.DeclareString("city", "the city")}),
		"revision":    revisionedWeather("3", "report weather", tool.Schema{tool.DeclareString("city", "the city")}),
		"description": revisionedWeather("2", "forecast weather", tool.Schema{tool.DeclareString("city", "a place")}),
		"schema":      revisionedWeather("2", "report weather", tool.Schema{tool.DeclareString("place", "the city")}),
	} {
		isWanted := name != "revision"
		if got := tool.IsCompatible(candidate, snapshot); got != isWanted {
			t.Errorf("%s: got compatibility %v, want %v", name, got, isWanted)
		}
	}
}

func TestASnapshotKeepsItsDefinitionWhileDelegatingToTheCurrentTool(t *testing.T) {
	original := revisionedWeather("2", "report weather", tool.Schema{tool.DeclareString("city", "the city")})
	current := revisionedWeather("2", "forecast weather", tool.Schema{tool.DeclareString("city", "a place")})
	bound := tool.WithSnapshot(current, tool.TakeSnapshot(original))

	if bound.GetDescription() != "report weather" || bound.GetSchema()[0].Description != "the city" {
		t.Errorf("got definition %#v", tool.Describe(bound))
	}
	call, err := bound.Parse(`{"city":"London"}`)
	if err != nil {
		t.Fatal(err)
	}
	result, err := call.Exec(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if result.Output != "sunny" {
		t.Errorf("got output %q", result.Output)
	}
}

func TestAnUnavailableToolKeepsItsFrozenContractAndRefusesExecution(t *testing.T) {
	original := revisionedWeather("2", "report weather", tool.Schema{tool.DeclareString("city", "the city")})
	unavailable := tool.BuildUnavailable(tool.TakeSnapshot(original), "weather changed")

	if !tool.IsCompatible(unavailable, tool.TakeSnapshot(original)) {
		t.Fatal("the unavailable tool did not preserve its contract")
	}
	call, err := unavailable.Parse(`{"city":"London"}`)
	if err != nil {
		t.Fatal(err)
	}
	if call.GetRendering().Subject != "London" {
		t.Errorf("got subject %q", call.GetRendering().Subject)
	}
	if _, err := call.Exec(t.Context()); err == nil || !strings.Contains(err.Error(), "weather changed") {
		t.Errorf("got %v", err)
	}
}

func TestASnapshotMarksSuccessAsTheCurrentToolDoes(t *testing.T) {
	original := revisionedWeather("2", "report weather", tool.Schema{})
	marking := tool.Implement(
		tool.Definition{Name: "weather", Description: "report weather", Schema: tool.Schema{}},
		func(struct{}) tool.CallRendering { return tool.CallRendering{} },
	).DeclareRevision("2").MarksSuccess().RunPlain(func(context.Context, struct{}) (string, error) {
		return "sunny", nil
	})

	if !tool.MarksSuccess(tool.WithSnapshot(marking, tool.TakeSnapshot(original))) {
		t.Error("expected a snapshot to mark success when the current tool does")
	}
	if tool.MarksSuccess(tool.WithSnapshot(original, tool.TakeSnapshot(marking))) {
		t.Error("expected a snapshot to leave success unmarked when the current tool does")
	}
	if tool.MarksSuccess(tool.BuildUnavailable(tool.TakeSnapshot(marking), "weather changed")) {
		t.Error("expected an unavailable tool, which never succeeds, to mark nothing")
	}
}
