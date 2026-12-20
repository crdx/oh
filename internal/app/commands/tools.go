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
	Request agent.Event
	Result  *agent.Event
}

func (self ToolCall) state() tasks.State {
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

func (self ToolCall) failure() string {
	if self.Result == nil || self.Result.Status == agent.SuccessStatus {
		return ""
	}
	return self.Result.Reason
}

func toolsDialog(managedTasks Tasks) *explorer.View {
	return explorer.New(explorer.Options{
		Title:       tr.ToolsDialogTitle,
		Empty:       tr.NoToolCalls,
		InitialItem: initialActivityItem(managedTasks.toolItems()),
		Items:       managedTasks.toolItems,
		Open: func(key string) overlay.Content {
			return document.Live(func() (document.Content, error) { return managedTasks.toolDialog(key) })
		},
	})
}

func (self Tasks) toolItems() []explorer.Item {
	var liveActivities, endedActivities []activity
	for index, made := range self.Calls() {
		subject := self.toolActivity(strconv.Itoa(index), made)
		if subject.isLive {
			liveActivities = append(liveActivities, subject)
		} else {
			endedActivities = append(endedActivities, subject)
		}
	}
	slices.Reverse(endedActivities)
	return activityItems(append(liveActivities, endedActivities...))
}

func (self Tasks) toolActivity(key string, made ToolCall) activity {
	state := made.state()
	subject := activity{
		key:     key,
		label:   self.toolLabel(made.Request),
		state:   state.Spoken(),
		outcome: taskRowState(state),
		isLive:  state.IsLive(),
	}
	if made.Result != nil {
		subject.isTimed = true
		subject.duration = made.Result.Took
	}
	return subject
}

func (self Tasks) toolLabel(request agent.Event) string {
	label := self.DescribeCall(request)
	if text := strutil.Flatten(strutil.JoinNonEmpty(label.Name, label.Subject)); text != "" {
		return text
	}
	return strutil.Flatten(request.Name)
}

func (self Tasks) toolDialog(key string) (document.Content, error) {
	calls := self.Calls()
	index, err := strconv.Atoi(key)
	if err != nil || index < 0 || index >= len(calls) {
		return document.Content{}, errToolCallGone
	}
	made := calls[index]
	subject := self.toolActivity(key, made)
	return document.Content{
		Title:  strutil.Flatten(made.Request.Name),
		Status: subject.frameStatus(subject.status(), activityDetail(strutil.Flatten(made.failure()))),
		Head:   self.DescribeCall(made.Request).Rows,
		Body:   document.Text(toolText(made)),
	}, nil
}

func toolText(made ToolCall) string {
	var parts []string
	var arguments bytes.Buffer
	if err := json.Indent(&arguments, []byte(made.Request.Arguments), "", "    "); err != nil {
		arguments.WriteString(made.Request.Arguments)
	}
	if arguments.Len() > 0 {
		parts = append(parts, markdown.HighlightText(strutil.StripControl(unescapeMarkup(arguments.String())), "json"))
	}
	if made.Result != nil {
		if output := strings.TrimRight(edit.Drawable(made.Result.Text), "\n"); strings.TrimSpace(output) != "" {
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

func (self *switchedView) Title() string {
	return self.view().Title()
}

func (self *switchedView) Status() string {
	return self.view().Status()
}

func (self *switchedView) Draw(columns int, lines int) []string {
	return self.view().Draw(columns, lines)
}

func (self *switchedView) Joints() overlay.Joints {
	return self.view().Joints()
}

func (self *switchedView) Apply(keypress key.Key) bool {
	if self.view().Apply(keypress) {
		return true
	}
	if keypress.Code != key.Rune || keypress.Value != switchViewKey || keypress.Mod != 0 {
		return false
	}
	self.index = 1 - self.index
	self.view().Refresh(time.Now())
	return true
}

func (self *switchedView) Refresh(now time.Time) {
	self.view().Refresh(now)
}

func (self *switchedView) IsLive() bool {
	return true
}

func (self *switchedView) view() *explorer.View {
	return self.views[self.index]
}
