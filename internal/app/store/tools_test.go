package store_test

import (
	"context"
	"testing"

	"crdx.org/oh/internal/app/store"
	"crdx.org/oh/pkg/tool"
)

func snapshottedTool() tool.Tool {
	return tool.Implement(
		tool.Definition{
			Name:        "weather",
			Description: "report weather in a city",
			Schema: tool.Schema{
				tool.DeclareString("city", "the city to look up"),
				tool.DeclareInteger("days", "how many days ahead").MakeOptional(),
				tool.DeclareEnum("unit", "the unit to report in", "celsius", "fahrenheit").MakeOptional(),
				tool.DeclareStringArray("layers", "the layers to include").MakeOptional(),
				tool.DeclareBoolean("detailed", "whether to include every hour"),
			},
		},
		func(struct{}) tool.CallRendering { return tool.CallRendering{} },
	).DeclareRevision("weather/v3").RunPlain(func(context.Context, struct{}) (string, error) {
		return "", nil
	})
}

func TestAChildPromptArraySurvivesToolFreezing(t *testing.T) {
	original := tool.Implement(tool.Definition{
		Name:        "subagent",
		Description: "start agents",
		Schema: tool.Schema{tool.DeclareObjectArray("subagents", "agent tasks", tool.Schema{
			tool.DeclareString("prompt", "individual task"),
		})},
	}, func(struct{}) tool.CallRendering { return tool.CallRendering{} }).RunPlain(func(context.Context, struct{}) (string, error) { return "", nil })
	frozen := store.FreezeTools([]tool.Tool{original})
	restored := store.RestoreTools(frozen)
	if len(restored) != 1 || len(restored[0].Definition.Schema) != 1 || len(restored[0].Definition.Schema[0].ItemSchema) != 1 {
		t.Fatalf("child task field disappeared: %+v", restored)
	}
	field := restored[0].Definition.Schema[0].ItemSchema[0]
	if field.Name != "prompt" || field.IsOptional() {
		t.Fatalf("required child prompt changed: %+v", field)
	}
}

func TestFrozenToolsRestoreTheirWholeContract(t *testing.T) {
	original := snapshottedTool()
	directory := t.TempDir()
	log, err := store.Create(directory, store.Meta{ToolDefinitions: store.FreezeTools([]tool.Tool{original})})
	if err != nil {
		t.Fatal(err)
	}
	if err := log.EnsurePersisted(); err != nil {
		t.Fatal(err)
	}
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}

	storedSession, err := store.Read(directory, log.GetName())
	if err != nil {
		t.Fatal(err)
	}
	restored := store.RestoreTools(storedSession.Meta.ToolDefinitions)
	if len(restored) != 1 {
		t.Fatalf("got %d restored tools", len(restored))
	}
	if !tool.IsCompatible(original, restored[0]) {
		t.Error("the restored contract is not compatible with its source")
	}
}

func TestASessionWithoutFrozenToolsRestoresNone(t *testing.T) {
	if snapshots := store.RestoreTools(nil); len(snapshots) != 0 {
		t.Errorf("got %v, want no snapshots", snapshots)
	}
}
