package tool

import (
	"context"
	"encoding/json"
	"errors"
)

type unavailableTool struct {
	snapshot Snapshot
	reason   string
}

func BuildUnavailable(snapshot Snapshot, reason string) Tool {
	return unavailableTool{snapshot: snapshot, reason: reason}
}

func IsUnavailable(subject Tool) bool {
	_, isUnavailable := subject.(unavailableTool)
	return isUnavailable
}

func (self unavailableTool) GetName() string              { return self.snapshot.Definition.Name }
func (self unavailableTool) GetDescription() string       { return self.snapshot.Definition.Description }
func (self unavailableTool) GetSchema() Schema            { return self.snapshot.Definition.Schema }
func (self unavailableTool) GetRevision() string          { return self.snapshot.Revision }
func (self unavailableTool) IsCompatibleWith(string) bool { return false }
func (self unavailableTool) IsConcurrent() bool           { return false }
func (self unavailableTool) GetStateKey() string          { return "" }

func (self unavailableTool) Render(arguments string) (CallRendering, bool) {
	return CallRendering{Subject: DescribeUnparsedArguments(self, arguments)}, true
}

func (self unavailableTool) Parse(arguments string) (ToolCall, error) {
	return _call{
		rendering: CallRendering{Subject: DescribeUnparsedArguments(self, arguments)},
		exec: func(context.Context) (ToolCallResult, error) {
			return ToolCallResult{}, errors.New(self.reason)
		},
	}, nil
}

func (self unavailableTool) Restore(json.RawMessage) error { return nil }
