package caps

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"crdx.org/oh/internal/app/access"
	"crdx.org/oh/internal/app/markdown"
	"crdx.org/oh/pkg/agent"
)

const ModeChange agent.Kind = "mode_change"

type modeRecord struct {
	Flags            string     `json:"flags"`
	Groups           string     `json:"groups,omitempty"`
	ToolGroups       ToolGroups `json:"tool_groups,omitempty"`
	FrozenToolGroups ToolGroups `json:"frozen_tool_groups,omitempty"`
	IsUnconfined     bool       `json:"unconfined,omitempty"`
}

func BuildModeEvent(grantedCaps Set) agent.Event {
	return agent.Event{Kind: ModeChange, State: encodeFlags(grantedCaps)}
}

func BuildModeToggleEvent(swappedCaps Set, grantedCaps Set) agent.Event {
	return agent.Event{
		Kind:  ModeChange,
		Name:  swappedCaps.GetFlag(),
		State: encodeFlags(grantedCaps),
	}
}

func (self *Mode) BuildEvent(swappedFlag string) agent.Event {
	current := self.state.GetCurrent()
	status := self.buildGroupStatus(current, self.toolGroups)
	return agent.Event{
		Kind: ModeChange,
		Name: swappedFlag,
		State: encodeMode(modeRecord{
			Flags:            current.caps.FormatFlags(),
			Groups:           status.GrantedFlags,
			ToolGroups:       self.activeToolGroups,
			FrozenToolGroups: self.toolGroups,
			IsUnconfined:     current.isUnconfined,
		}),
	}
}

func decodeMode(event agent.Event) (modeRecord, error) {
	var flags string
	if err := json.Unmarshal(event.State, &flags); err == nil {
		return modeRecord{Flags: flags}, nil
	}

	var record modeRecord
	if err := json.Unmarshal(event.State, &record); err != nil {
		return modeRecord{}, err
	}
	if _, _, err := ParseWithGroups(record.Flags+record.Groups, record.getFrozenToolGroups().ListCustomFlags()); err != nil {
		return modeRecord{}, err
	}
	return record, nil
}

func (self modeRecord) getFrozenToolGroups() ToolGroups {
	if len(self.FrozenToolGroups) > 0 {
		return self.FrozenToolGroups
	}
	return self.ToolGroups
}

func DecodeGrantedCaps(event agent.Event) (Set, error) {
	record, err := decodeMode(event)
	if err != nil {
		return 0, err
	}

	return Parse(record.Flags)
}

func DecodeFlags(event agent.Event) (string, error) {
	record, err := decodeMode(event)
	if err != nil {
		return "", err
	}
	grantedCaps, err := Parse(record.Flags)
	if err != nil {
		return "", err
	}
	return grantedCaps.FormatFlags() + record.Groups, nil
}

func FormatModeNotices(event agent.Event) ([]string, bool) {
	record, err := decodeMode(event)
	if err != nil || event.Name == "" {
		return nil, false
	}

	grantedCaps, err := Parse(record.Flags)
	if err != nil {
		return nil, false
	}

	var notices []string
	if swappedCaps, isBuiltIn := FindByFlag(event.Name); isBuiltIn {
		notices = formatChangeNotices(swappedCaps, grantedCaps, record.IsUnconfined)
	}
	if toolNames, isKnown := record.ToolGroups[event.Name]; isKnown {
		isGranted := strings.Contains(record.Groups, event.Name)
		if groupedCaps, isBuiltIn := FindByFlag(event.Name); isBuiltIn {
			isGranted = grantedCaps.Has(groupedCaps)
		}
		notices = append(notices, formatToolAccessNotices(toolNames, isGranted)...)
	}

	return notices, len(notices) > 0
}

func RemoveModeFlag(event agent.Event, swappedFlag string) agent.Event {
	record, err := decodeMode(event)
	if err != nil {
		return event
	}

	if swappedCaps, isBuiltIn := FindByFlag(swappedFlag); isBuiltIn {
		grantedCaps, parseErr := Parse(record.Flags)
		if parseErr != nil {
			return event
		}
		record.Flags = (grantedCaps ^ swappedCaps).FormatFlags()
	} else {
		record.Groups = toggleGroupFlag(record.Groups, swappedFlag)
	}
	event.State = encodeMode(record)

	return event
}

func toggleGroupFlag(flags string, swappedFlag string) string {
	set := make(map[string]struct{})
	for _, flag := range flags {
		set[string(flag)] = struct{}{}
	}
	if _, isPresent := set[swappedFlag]; isPresent {
		delete(set, swappedFlag)
	} else {
		set[swappedFlag] = struct{}{}
	}
	return strings.Join(slices.Sorted(maps.Keys(set)), "")
}

func FindLastRecordedMode(events []agent.Event) (Set, bool) {
	return access.FindLastRecorded(events, ModeChange, DecodeGrantedCaps)
}

func FindLastRecordedToolGroups(events []agent.Event) (string, ToolGroups, bool) {
	record, found := access.FindLastRecorded(events, ModeChange, decodeMode)
	return record.Groups, record.getFrozenToolGroups().Clone(), found
}

func encodeFlags(grantedCaps Set) json.RawMessage {
	return encodeMode(modeRecord{Flags: grantedCaps.FormatFlags()})
}

func encodeMode(record modeRecord) json.RawMessage {
	var value any = record
	if record.Groups == "" && len(record.ToolGroups) == 0 && len(record.FrozenToolGroups) == 0 && !record.IsUnconfined {
		value = record.Flags
	}
	encodedMode, err := json.Marshal(value)
	if err != nil {
		return nil
	}

	return encodedMode
}

type taskStopReason struct {
	Path string `json:"path,omitempty"`
}

const TaskStop agent.Kind = "task_stop"

func BuildTaskStopEvent(taskID string, withdrawnCaps Set) agent.Event {
	return agent.Event{Kind: TaskStop, Name: taskID, State: encodeFlags(withdrawnCaps)}
}

func BuildTaskStoppedForPathEvent(taskID string, path string) agent.Event {
	encodedReason, err := json.Marshal(taskStopReason{Path: path})
	if err != nil {
		return agent.Event{}
	}

	return agent.Event{Kind: TaskStop, Name: taskID, State: encodedReason}
}

func BuildTaskStoppedForGroupEvent(taskID string, group string) agent.Event {
	encodedReason, err := json.Marshal(struct {
		Group string `json:"group"`
	}{Group: group})
	if err != nil {
		return agent.Event{}
	}
	return agent.Event{Kind: TaskStop, Name: taskID, State: encodedReason}
}

func BuildTaskStoppedByUserEvent(taskID string) agent.Event {
	return agent.Event{Kind: TaskStop, Name: taskID}
}

func FormatTaskStopNotice(event agent.Event) (string, bool) {
	if event.Name == "" {
		return "", false
	}

	if len(event.State) == 0 {
		return fmt.Sprintf("Task %s stopped from the keyboard.", markdown.FormatCodeSpan(event.Name)), true
	}

	reason := FormatTaskStopReason(event)
	if reason == "" {
		return "", false
	}

	return fmt.Sprintf("Task %s stopped (%s).", markdown.FormatCodeSpan(event.Name), reason), true
}

func FormatTaskStopReason(event agent.Event) string {
	if len(event.State) == 0 {
		return "user stopped it"
	}

	var stopReason taskStopReason
	if err := json.Unmarshal(event.State, &stopReason); err == nil && stopReason.Path != "" {
		return "access to " + stopReason.Path + " revoked"
	}
	var groupReason struct {
		Group string `json:"group"`
	}
	if err := json.Unmarshal(event.State, &groupReason); err == nil && groupReason.Group != "" {
		return "tool group " + groupReason.Group + " withdrawn"
	}

	withdrawnCaps, err := DecodeGrantedCaps(event)
	if err != nil {
		return ""
	}

	return formatWithdrawal(withdrawnCaps)
}
