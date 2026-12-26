package title

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"crdx.org/oh/internal/stop"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/tool"
)

const (
	Name           = "title"
	maxTitleLength = 50
)

type Args struct {
	Title string `json:"title"`
}

func New() tool.Tool {
	givenTitles := &titles{}

	return tool.Implement(
		tool.Definition{
			Name: Name,
			Description: "title the conversation, summing up all of it so far, never only the latest request; " +
				"set a title as soon as the task is clear, keep it while it fits, and widen it when a new request does not",
			Schema: tool.Schema{
				tool.DeclareString("title", `a 3-word slug that sums up the whole conversation, like "fix-picker-clipping"`),
			},
		},
		Describe,
	).
		DeclareState(agent.TitleStateKey, givenTitles.restore).
		IsEmbarrassinglyParallel().
		Validate(validate).
		Run(givenTitles.exec)
}

func Describe(args Args) tool.CallRendering {
	return tool.CallRendering{Subject: normalise(args), ReportsStatus: true}
}

func normalise(args Args) string {
	return strings.ToLower(strutil.Flatten(args.Title))
}

func validate(args Args) error {
	title := normalise(args)
	if title == "" {
		return errors.New("title is required")
	}
	if utf8.RuneCountInString(title) > maxTitleLength {
		return fmt.Errorf("title exceeds %d characters", maxTitleLength)
	}

	return nil
}

type titles struct {
	mutex   sync.Mutex
	current string
}

func (self *titles) exec(ctx context.Context, args Args) (tool.ToolCallResult, error) {
	if ctx.Err() != nil {
		return tool.ToolCallResult{}, stop.NotRun(ctx)
	}
	title := normalise(args)

	self.mutex.Lock()
	isUnchanged := title == self.current
	self.mutex.Unlock()

	if isUnchanged {
		if ctx.Err() != nil {
			return tool.ToolCallResult{}, stop.BuildError(ctx, "the title change")
		}
		return tool.ToolCallResult{Output: "title unchanged: " + strconv.Quote(title)}, nil
	}

	state, err := json.Marshal(agent.TitleState{Title: title})
	if err != nil {
		return tool.ToolCallResult{}, err
	}
	if ctx.Err() != nil {
		return tool.ToolCallResult{}, stop.BuildError(ctx, "the title change")
	}

	return tool.ToolCallResult{
		Output: "session titled " + strconv.Quote(title),
		State:  state,
	}, nil
}

func (self *titles) restore(payload json.RawMessage) error {
	var state agent.TitleState
	if err := json.Unmarshal(payload, &state); err != nil {
		return err
	}

	self.mutex.Lock()
	defer self.mutex.Unlock()
	self.current = state.Title

	return nil
}
