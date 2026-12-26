package codex

import (
	"encoding/json"
	"testing"

	"crdx.org/oh/pkg/tool"
)

type sizedTool struct{}

func (sizedTool) GetName() string              { return "read" }
func (sizedTool) GetDescription() string       { return "read a file" }
func (sizedTool) GetSchema() tool.Schema       { return tool.Schema{} }
func (sizedTool) GetRevision() string          { return "1" }
func (sizedTool) IsCompatibleWith(string) bool { return false }
func (sizedTool) IsConcurrent() bool           { return true }
func (sizedTool) GetStateKey() string          { return "" }
func (sizedTool) Render(string) (tool.CallRendering, bool) {
	return tool.CallRendering{}, true
}
func (sizedTool) Parse(string) (tool.ToolCall, error) { return nil, nil } //nolint:nilnil // the stub is never parsed
func (sizedTool) Restore(json.RawMessage) error       { return nil }

func TestToolsTextIsTheWireDefinitions(t *testing.T) {
	const wire = `[{"type":"function","name":"read","description":"read a file","strict":false,"parameters":{"type":"object","properties":{},"additionalProperties":false}}]`

	if got := FormatTools([]tool.Tool{sizedTool{}}); got != wire {
		t.Errorf("got %s, want %s", got, wire)
	}
}
