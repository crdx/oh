package commands

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/internal/app/markdown"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/ui/document"
	"crdx.org/oh/pkg/ui/explorer"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/overlay"
)

const switchViewKey = 't'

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

func buildToolsDialog(managedTasks Tasks) *explorer.View {
	return explorer.New(explorer.Options{
		Title:       tr.ToolsDialogTitle,
		Empty:       tr.NoToolCalls,
		InitialItem: chooseInitialActivityItem(managedTasks.buildToolItems()),
		Items:       managedTasks.buildToolItems,
		Open: func(key string) overlay.Content {
			return document.LoadLive(func() (document.Content, error) { return managedTasks.buildToolDialog(key) })
		},
	})
}

func (self Tasks) buildToolItems() []explorer.Item {
	var liveActivities, endedActivities []activity
	for _, toolCall := range self.Calls() {
		subject := self.buildToolActivity(toolCall)
		if subject.isLive {
			liveActivities = append(liveActivities, subject)
		} else {
			endedActivities = append(endedActivities, subject)
		}
	}
	slices.Reverse(endedActivities)
	return buildActivityItems(append(liveActivities, endedActivities...))
}

func (self Tasks) buildToolActivity(toolCall ToolCall) activity {
	state := toolCall.resolveState()
	subject := activity{
		key:     strconv.Itoa(toolCall.Number),
		label:   self.formatToolLabel(toolCall.Request),
		state:   state.FormatSpoken(),
		outcome: resolveTaskRowState(state),
		isLive:  state.IsLive(),
	}
	if toolCall.Result != nil {
		subject.isTimed = true
		subject.duration = toolCall.Result.Took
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
	index := slices.IndexFunc(calls, func(toolCall ToolCall) bool { return strconv.Itoa(toolCall.Number) == key })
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

type switchedView struct {
	views [2]*explorer.View
	index int
}

func (self *switchedView) GetTitle() string {
	return self.getView().GetTitle()
}

func (self *switchedView) GetStatus() string {
	return self.getView().GetStatus()
}

func (self *switchedView) Draw(columns int, lines int) []string {
	return self.getView().Draw(columns, lines)
}

func (self *switchedView) GetJoints() overlay.Joints {
	return self.getView().GetJoints()
}

func (self *switchedView) Apply(keypress key.Key) bool {
	if self.getView().Apply(keypress) {
		return true
	}
	if keypress.Code != key.Rune || keypress.Value != switchViewKey || keypress.Mod != 0 {
		return false
	}
	self.index = 1 - self.index
	self.getView().Refresh(time.Now())
	return true
}

func (self *switchedView) Refresh(now time.Time) {
	self.getView().Refresh(now)
}

func (self *switchedView) IsLive() bool {
	return true
}

func (self *switchedView) getView() *explorer.View {
	return self.views[self.index]
}
