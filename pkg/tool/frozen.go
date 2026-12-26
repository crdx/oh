package tool

import "encoding/json"

type frozenTool struct {
	current  Tool
	snapshot Snapshot
}

func WithSnapshot(current Tool, snapshot Snapshot) Tool {
	return frozenTool{current: current, snapshot: snapshot}
}

func (self frozenTool) GetName() string        { return self.snapshot.Definition.Name }
func (self frozenTool) GetDescription() string { return self.snapshot.Definition.Description }
func (self frozenTool) GetSchema() Schema      { return self.snapshot.Definition.Schema }
func (self frozenTool) GetRevision() string    { return self.snapshot.Revision }
func (self frozenTool) IsConcurrent() bool     { return self.current.IsConcurrent() }
func (self frozenTool) GetStateKey() string    { return self.current.GetStateKey() }
func (self frozenTool) MarksSuccess() bool     { return MarksSuccess(self.current) }

func (self frozenTool) Render(arguments string) (CallRendering, bool) {
	return RenderUnder(self.current, self.snapshot.Definition.Schema, arguments)
}

func (self frozenTool) Parse(arguments string) (ToolCall, error) {
	return ParseUnder(self.current, self.snapshot.Definition.Schema, arguments)
}

func (self frozenTool) Restore(state json.RawMessage) error {
	return self.current.Restore(state)
}
