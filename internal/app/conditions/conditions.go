package conditions

import (
	"encoding/json"
	"strings"

	"crdx.org/oh/internal/app/access"
	"crdx.org/oh/internal/sandbox"
	"crdx.org/oh/pkg/agent"
)

type Conditions struct {
	UnixSockets bool `json:"unix_sockets"`
	IPv6        bool `json:"ipv6"`
	Interactive bool `json:"interactive"`
}

func Probe(isYolo bool, isInteractive bool) Conditions {
	return Conditions{
		UnixSockets: isYolo || sandbox.AreUnixSocketsReachable(),
		IPv6:        sandbox.IsIPv6Reachable(),
		Interactive: isInteractive,
	}
}

type State struct {
	state *access.State[Conditions]
}

func NewRestored(current Conditions, knownConditions Conditions) *State {
	return &State{state: access.NewRestored(current, knownConditions, buildDefinition())}
}

type Restoration struct {
	State         *State
	Change        agent.Event
	IsChanged     bool
	NeedsBaseline bool
}

func Restore(
	createdConditions *Conditions,
	events []agent.Event,
	current Conditions,
) (Restoration, error) {
	knownConditions := current
	isKnown := false
	if createdConditions != nil {
		knownConditions = *createdConditions
		isKnown = true
	}
	if recordedConditions, found := FindLastRecorded(events); found {
		knownConditions = recordedConditions
		isKnown = true
	}

	change, err := BuildChangeEvent(knownConditions, current)
	if err != nil {
		return Restoration{}, err
	}

	_, isChanged := FormatNotices(change)

	return Restoration{
		State:         NewRestored(current, knownConditions),
		Change:        change,
		IsChanged:     isChanged,
		NeedsBaseline: !isKnown,
	}, nil
}

func (self *State) Peek() string {
	return self.state.Peek()
}

func (self *State) Inject() string {
	return self.state.Inject()
}

func buildDefinition() access.Definition[Conditions] {
	return access.Definition[Conditions]{
		Clone:    func(current Conditions) Conditions { return current },
		Describe: describeChanges,
	}
}

func describeChanges(knownConditions Conditions, current Conditions) string {
	return strings.Join(formatChangeNotices(knownConditions, current), " ")
}

func formatChangeNotices(knownConditions Conditions, current Conditions) []string {
	var notices []string

	if knownConditions.UnixSockets != current.UnixSockets {
		notices = append(notices, formatUnixSocketNotice(current.UnixSockets))
	}

	if knownConditions.IPv6 != current.IPv6 {
		notices = append(notices, formatAddressNotice(current.IPv6))
	}

	if knownConditions.Interactive != current.Interactive {
		notices = append(notices, FormatInteractionNotice(current.Interactive))
	}

	return notices
}

func formatUnixSocketNotice(areTheyReachable bool) string {
	if areTheyReachable {
		return "Unix sockets now work under /tmp, not the workspace."
	}

	return "Unix sockets no longer work."
}

func formatAddressNotice(isIPv6Reachable bool) string {
	if isIPv6Reachable {
		return "IPv6 available; ::1 reaches the sandbox loopback."
	}

	return "IPv6 unavailable; use 127.0.0.1."
}

func FormatInteractionNotice(isInteractive bool) string {
	if isInteractive {
		return "The session is interactive: questions, approvals, and /! commands for the user are available. A background task wakes the conversation when it ends."
	}

	return "The session is non-interactive: questions, approvals, and /! commands for the user are unavailable. Background tasks are unavailable in non-interactive sessions."
}

const Change agent.Kind = "conditions_change"

type eventState struct {
	KnownConditions Conditions `json:"known"`
	Current         Conditions `json:"current"`
}

func BuildChangeEvent(knownConditions Conditions, current Conditions) (agent.Event, error) {
	state, err := json.Marshal(eventState{KnownConditions: knownConditions, Current: current})
	if err != nil {
		return agent.Event{}, err
	}

	return agent.Event{Kind: Change, State: state}, nil
}

func decodeEvent(event agent.Event) (Conditions, error) {
	var state eventState
	if err := json.Unmarshal(event.State, &state); err != nil {
		return Conditions{}, err
	}

	return state.Current, nil
}

func FindLastRecorded(events []agent.Event) (Conditions, bool) {
	return access.FindLastRecorded(events, Change, decodeEvent)
}

func Summarise(event agent.Event) (string, bool) {
	if event.Kind != Change {
		return "", false
	}

	var state eventState
	if err := json.Unmarshal(event.State, &state); err != nil {
		return "", false
	}

	var facilities []string
	if state.KnownConditions.UnixSockets != state.Current.UnixSockets {
		facilities = append(facilities, "unix sockets")
	}
	if state.KnownConditions.IPv6 != state.Current.IPv6 {
		facilities = append(facilities, "ipv6")
	}
	if state.KnownConditions.Interactive != state.Current.Interactive {
		facilities = append(facilities, "asking the user")
	}

	if len(facilities) == 0 {
		return "", false
	}

	return strings.Join(facilities, ", "), true
}

func FormatNotices(event agent.Event) ([]string, bool) {
	if event.Kind != Change {
		return nil, false
	}

	var state eventState
	if err := json.Unmarshal(event.State, &state); err != nil {
		return nil, false
	}

	notices := formatChangeNotices(state.KnownConditions, state.Current)

	return notices, len(notices) > 0
}
