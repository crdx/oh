package tool

import (
	"context"
	"encoding/json"
	"time"
)

type _tool struct {
	name                string
	description         string
	schema              Schema
	revision            string
	compatibleRevisions map[string]struct{}
	parse               func(schema Schema, arguments string) (_call, error)
	render              func(schema Schema, arguments string) (CallRendering, bool)

	parallel           bool
	isSuccessMarked    bool
	isRestartable      bool
	startsInBackground bool
	stateName          string
	restore            Restorer
	fallback           CallRendering
}

func (self _tool) GetName() string        { return self.name }
func (self _tool) GetDescription() string { return self.description }
func (self _tool) GetSchema() Schema      { return self.schema }
func (self _tool) GetRevision() string    { return self.revision }
func (self _tool) IsCompatibleWith(revision string) bool {
	_, isCompatible := self.compatibleRevisions[revision]
	return isCompatible
}
func (self _tool) IsConcurrent() bool       { return self.parallel }
func (self _tool) GetStateKey() string      { return self.stateName }
func (self _tool) MarksSuccess() bool       { return self.isSuccessMarked }
func (self _tool) IsRestartable() bool      { return self.isRestartable }
func (self _tool) StartsInBackground() bool { return self.startsInBackground }
func (self _tool) Render(arguments string) (CallRendering, bool) {
	return self.render(self.schema, arguments)
}

func (self _tool) RenderUnder(schema Schema, arguments string) (CallRendering, bool) {
	return self.render(schema, arguments)
}

func (self _tool) Restore(state json.RawMessage) error {
	if self.restore == nil {
		return nil
	}

	return self.restore(state)
}

func (self _tool) Parse(arguments string) (ToolCall, error) {
	return self.ParseUnder(self.schema, arguments)
}

func (self _tool) ParseUnder(schema Schema, arguments string) (ToolCall, error) {
	call, err := self.parse(schema, arguments)
	if err != nil {
		return nil, err
	}

	return call, nil
}

type _call struct {
	rendering CallRendering
	timeLimit time.Duration
	exec      func(ctx context.Context) (ToolCallResult, error)
}

func (self _call) GetRendering() CallRendering { return self.rendering }
func (self _call) GetTimeLimit() time.Duration { return self.timeLimit }

func (self _call) Exec(ctx context.Context) (ToolCallResult, error) { return self.exec(ctx) }
