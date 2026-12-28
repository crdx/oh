package commands

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/internal/app/markdown"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/ui/document"
)

const toolCallKeyPrefix = "call:"

var errToolCallGone = errors.New("the tool call is no longer listed")

type ToolCall struct {
	Number  int
	Request agent.Event
	Result  *agent.Event
}

func (self ToolCall) resolveState() tasks.State {
	if self.Result == nil {
		return tasks.Running
	}
	switch self.Result.Status {
	case agent.ErrorStatus:
		return tasks.Failed
	case agent.CancelledStatus:
		return tasks.Stopped
	case agent.InfoStatus, agent.SuccessStatus, agent.WarningStatus:
	}
	return tasks.Done
}

func (self ToolCall) getFailure() string {
	if self.Result == nil || self.Result.Status == agent.SuccessStatus {
		return ""
	}
	return self.Result.Reason
}

func formatToolCallKey(number int) string {
	return toolCallKeyPrefix + strconv.Itoa(number)
}

func isToolCallKey(key string) bool {
	return strings.HasPrefix(key, toolCallKeyPrefix)
}

func (self Tasks) buildToolActivity(toolCall ToolCall) activity {
	state := toolCall.resolveState()
	subject := activity{
		key:     formatToolCallKey(toolCall.Number),
		label:   self.formatToolLabel(toolCall.Request),
		state:   state.FormatSpoken(),
		outcome: resolveTaskRowState(state),
		isLive:  state.IsLive(),
	}
	if toolCall.Result != nil {
		subject.isTimed = true
		subject.duration = toolCall.Result.Took
		subject.endedAt = toolCall.Result.RecordedAt
	}
	return subject
}

func (self Tasks) formatToolLabel(request agent.Event) string {
	label := self.DescribeCall(request)
	if text := strutil.Flatten(strutil.JoinNonEmpty(label.Name, label.Subject)); text != "" {
		return text
	}
	return strutil.Flatten(request.Name)
}

func (self Tasks) buildToolDialog(key string) (document.Content, error) {
	calls := self.Calls()
	index := slices.IndexFunc(calls, func(toolCall ToolCall) bool { return formatToolCallKey(toolCall.Number) == key })
	if index < 0 {
		return document.Content{}, errToolCallGone
	}
	toolCall := calls[index]
	subject := self.buildToolActivity(toolCall)
	return document.Content{
		Title:  strutil.Flatten(toolCall.Request.Name),
		Status: subject.formatFrameStatus(subject.formatStatus(), formatActivityDetail(strutil.Flatten(toolCall.getFailure()))),
		Head:   self.DescribeCall(toolCall.Request).RenderRows,
		Body:   document.BuildText(formatToolText(toolCall)),
	}, nil
}

func formatToolText(toolCall ToolCall) string {
	var parts []string
	var arguments bytes.Buffer
	if err := json.Indent(&arguments, []byte(toolCall.Request.Arguments), "", "    "); err != nil {
		arguments.WriteString(toolCall.Request.Arguments)
	}
	if arguments.Len() > 0 {
		parts = append(parts, markdown.HighlightText(strutil.StripControl(unescapeMarkup(arguments.String())), "json"))
	}
	if toolCall.Result != nil {
		if output := strings.TrimRight(edit.MakeDrawable(toolCall.Result.Text), "\n"); strings.TrimSpace(output) != "" {
			parts = append(parts, output)
		}
	}
	return strings.Join(parts, "\n\n")
}

var markupEscapes = map[string]byte{
	"u0026": '&',
	"u003c": '<',
	"u003e": '>',
}

func unescapeMarkup(text string) string {
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] != '\\' || i+1 >= len(text) {
			out.WriteByte(text[i])
			continue
		}
		if character, isMarkup := markupEscapes[text[i+1:min(i+6, len(text))]]; isMarkup {
			out.WriteByte(character)
			i += 5
			continue
		}
		out.WriteString(text[i : i+2])
		i++
	}
	return out.String()
}
