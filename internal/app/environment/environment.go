package environment

import (
	"encoding/json"
	"slices"
	"strings"

	"crdx.org/oh/internal/app/access"
	"crdx.org/oh/internal/app/markdown"
	"crdx.org/oh/internal/app/shell"
	"crdx.org/oh/internal/app/skill"
	"crdx.org/oh/pkg/agent"
)

type Sandbox struct {
	DeniedPaths     []string `json:"deny,omitempty"`
	ReadPaths       []string `json:"read,omitempty"`
	WritePaths      []string `json:"write,omitempty"`
	ExecutablePaths []string `json:"exec,omitempty"`
	PathDirectories []string `json:"path,omitempty"`
	HomePaths       []string `json:"home,omitempty"`
}

type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Location    string `json:"location"`
}

type Snapshot struct {
	Sandbox      Sandbox `json:"sandbox"`
	Skills       []Skill `json:"skills,omitempty"`
	IsRepository bool    `json:"is_repository"`
	PortHostname string  `json:"port_hostname"`
	WireLogPath  string  `json:"wire_log_path,omitempty"`
}

func Capture(paths shell.Paths, availableSkills []skill.Skill, isRepository bool, portHostname string, wireLogPath string) Snapshot {
	skills := make([]Skill, len(availableSkills))
	for index, availableSkill := range availableSkills {
		skills[index] = Skill{
			Name:        availableSkill.Name,
			Description: availableSkill.Description,
			Location:    availableSkill.Location,
		}
	}

	return canonicaliseSnapshot(Snapshot{
		Sandbox: Sandbox{
			DeniedPaths:     paths.Deny,
			ReadPaths:       paths.Read,
			WritePaths:      paths.Write,
			ExecutablePaths: paths.Exec,
			PathDirectories: paths.Path,
			HomePaths:       paths.Home,
		},
		Skills:       skills,
		IsRepository: isRepository,
		PortHostname: portHostname,
		WireLogPath:  wireLogPath,
	})
}

type State struct {
	state *access.State[Snapshot]
}

func NewRestored(current Snapshot, knownEnvironment Snapshot) *State {
	return &State{state: access.NewRestored(current, knownEnvironment, buildDefinition())}
}

func (self *State) Peek() string {
	return self.state.Peek()
}

func (self *State) Inject() string {
	return self.state.Inject()
}

type Restoration struct {
	State         *State
	Change        agent.Event
	IsChanged     bool
	NeedsBaseline bool
}

func Restore(createdEnvironment *Snapshot, events []agent.Event, current Snapshot) (Restoration, error) {
	current = canonicaliseSnapshot(current)
	knownEnvironment := current
	isKnown := false
	if createdEnvironment != nil {
		knownEnvironment = canonicaliseSnapshot(*createdEnvironment)
		isKnown = true
	}
	if recordedEnvironment, isFound := FindLastRecorded(events); isFound {
		knownEnvironment = recordedEnvironment
		isKnown = true
	}

	change, err := BuildChangeEvent(knownEnvironment, current)
	if err != nil {
		return Restoration{}, err
	}
	_, isChanged := FormatNotices(change)

	return Restoration{
		State:         NewRestored(current, knownEnvironment),
		Change:        change,
		IsChanged:     isChanged,
		NeedsBaseline: !isKnown,
	}, nil
}

func buildDefinition() access.Definition[Snapshot] {
	return access.Definition[Snapshot]{
		Clone:    canonicaliseSnapshot,
		Describe: describeChanges,
	}
}

func canonicaliseSnapshot(snapshot Snapshot) Snapshot {
	snapshot.Sandbox = Sandbox{
		DeniedPaths:     canonicaliseSet(snapshot.Sandbox.DeniedPaths),
		ReadPaths:       canonicaliseSet(snapshot.Sandbox.ReadPaths),
		WritePaths:      canonicaliseSet(snapshot.Sandbox.WritePaths),
		ExecutablePaths: canonicaliseSet(snapshot.Sandbox.ExecutablePaths),
		PathDirectories: compactOrdered(snapshot.Sandbox.PathDirectories),
		HomePaths:       canonicaliseSet(snapshot.Sandbox.HomePaths),
	}
	snapshot.Skills = slices.Clone(snapshot.Skills)
	slices.SortFunc(snapshot.Skills, func(left Skill, right Skill) int {
		if byLocation := strings.Compare(left.Location, right.Location); byLocation != 0 {
			return byLocation
		}
		return strings.Compare(left.Name, right.Name)
	})
	snapshot.Skills = slices.Compact(snapshot.Skills)
	return snapshot
}

func canonicaliseSet(values []string) []string {
	values = slices.Clone(values)
	slices.Sort(values)
	return slices.Compact(values)
}

func compactOrdered(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	compactedValues := make([]string, 0, len(values))
	for _, value := range values {
		if _, isSeen := seen[value]; isSeen {
			continue
		}
		seen[value] = struct{}{}
		compactedValues = append(compactedValues, value)
	}
	return compactedValues
}

func describeChanges(knownEnvironment Snapshot, current Snapshot) string {
	return strings.Join(formatChangeNotices(knownEnvironment, current, modelSkillWording), " ")
}

func formatChangeNotices(
	knownEnvironment Snapshot,
	current Snapshot,
	wording skillWording,
) []string {
	var notices []string
	notices = append(notices, formatSetChangeNotices("Sandbox deny entries", knownEnvironment.Sandbox.DeniedPaths, current.Sandbox.DeniedPaths)...)
	if len(subtract(current.Sandbox.DeniedPaths, knownEnvironment.Sandbox.DeniedPaths)) > 0 {
		notices = append(notices, "Paths denied by grant.deny appear empty and unreadable; treat them as sandbox artefacts.")
	}
	notices = append(notices, formatSetChangeNotices("Configured read-only paths", knownEnvironment.Sandbox.ReadPaths, current.Sandbox.ReadPaths)...)
	notices = append(notices, formatSetChangeNotices("Configured read-write paths", knownEnvironment.Sandbox.WritePaths, current.Sandbox.WritePaths)...)
	notices = append(notices, formatSetChangeNotices("Configured executable paths", knownEnvironment.Sandbox.ExecutablePaths, current.Sandbox.ExecutablePaths)...)
	if !slices.Equal(knownEnvironment.Sandbox.PathDirectories, current.Sandbox.PathDirectories) {
		notices = append(notices, "Configured PATH directories are now, in order: "+joinCodeSpansOrNone(current.Sandbox.PathDirectories)+".")
	}
	notices = append(notices, formatSetChangeNotices("Configured home paths", knownEnvironment.Sandbox.HomePaths, current.Sandbox.HomePaths)...)
	notices = append(notices, formatSkillChangeNotices(knownEnvironment.Skills, current.Skills, wording)...)
	if knownEnvironment.IsRepository != current.IsRepository {
		if current.IsRepository {
			notices = append(notices, "The workspace is now a Git repository.")
		} else {
			notices = append(notices, "The workspace is no longer a Git repository.")
		}
	}
	if knownEnvironment.PortHostname != current.PortHostname {
		notices = append(notices,
			"Host-facing URLs for forwarded sandbox ports now use "+markdown.FormatCodeSpan(current.PortHostname)+
				" instead of "+markdown.FormatCodeSpan(knownEnvironment.PortHostname)+".",
		)
	}
	if current.WireLogPath != "" && knownEnvironment.WireLogPath != current.WireLogPath {
		previousPath := knownEnvironment.WireLogPath
		if previousPath == "" {
			previousPath = "wire.http.zst"
		}
		notices = append(notices, "The wire log moved from "+markdown.FormatCodeSpan(previousPath)+" to "+markdown.FormatCodeSpan(current.WireLogPath)+" in this session directory.")
	}
	return notices
}

func formatSetChangeNotices(subject string, knownValues []string, current []string) []string {
	removedValues := subtract(knownValues, current)
	addedValues := subtract(current, knownValues)
	slices.Sort(removedValues)
	slices.Sort(addedValues)

	var notices []string
	if len(addedValues) > 0 {
		notices = append(notices, subject+" added: "+joinCodeSpans(addedValues)+".")
	}
	if len(removedValues) > 0 {
		notices = append(notices, subject+" removed: "+joinCodeSpans(removedValues)+".")
	}
	return notices
}

func subtract(left []string, right []string) []string {
	rightValues := make(map[string]struct{}, len(right))
	for _, value := range right {
		rightValues[value] = struct{}{}
	}

	var differentValues []string
	for _, value := range left {
		if _, isPresent := rightValues[value]; !isPresent {
			differentValues = append(differentValues, value)
		}
	}
	return differentValues
}

func joinCodeSpans(values []string) string {
	markedValues := make([]string, len(values))
	for index, value := range values {
		markedValues[index] = markdown.FormatCodeSpan(value)
	}
	return strings.Join(markedValues, ", ")
}

func joinCodeSpansOrNone(values []string) string {
	if len(values) == 0 {
		return "none"
	}
	return joinCodeSpans(values)
}

func formatSkillChangeNotices(
	knownSkills []Skill,
	current []Skill,
	wording skillWording,
) []string {
	knownByLocation := make(map[string]Skill, len(knownSkills))
	for _, foundSkill := range knownSkills {
		knownByLocation[foundSkill.Location] = foundSkill
	}
	currentByLocation := make(map[string]Skill, len(current))
	for _, foundSkill := range current {
		currentByLocation[foundSkill.Location] = foundSkill
	}

	var addedSkills, removedSkills, changedSkills []string
	for _, foundSkill := range current {
		previous, wasKnown := knownByLocation[foundSkill.Location]
		switch {
		case !wasKnown:
			addedSkills = append(addedSkills, wording.addedSkill(foundSkill))
		case previous != foundSkill:
			changedSkills = append(changedSkills, wording.changedSkill(previous, foundSkill))
		}
	}
	for _, foundSkill := range knownSkills {
		if _, isCurrent := currentByLocation[foundSkill.Location]; !isCurrent {
			removedSkills = append(removedSkills, identifySkill(foundSkill))
		}
	}

	var notices []string
	if len(addedSkills) > 0 {
		notices = append(notices, "Skills now available: "+strings.Join(addedSkills, "; ")+".")
	}
	if len(removedSkills) > 0 {
		notices = append(notices, "Skills no longer available: "+strings.Join(removedSkills, "; ")+".")
	}
	if len(changedSkills) > 0 {
		notices = append(notices, "Skills changed: "+strings.Join(changedSkills, "; ")+".")
	}
	return notices
}

type skillWording struct {
	addedSkill   func(Skill) string
	changedSkill func(Skill, Skill) string
}

var (
	userSkillWording  = skillWording{addedSkill: identifySkill, changedSkill: identifySkillChange}
	modelSkillWording = skillWording{addedSkill: describeSkill, changedSkill: describeSkillChange}
)

func identifySkill(foundSkill Skill) string {
	return markdown.FormatCodeSpan(foundSkill.Name) + " at " + markdown.FormatCodeSpan(foundSkill.Location)
}

func describeSkill(foundSkill Skill) string {
	return identifySkill(foundSkill) + ": " + compactText(foundSkill.Description)
}

func identifySkillChange(previous Skill, current Skill) string {
	identity := markdown.FormatCodeSpan(current.Name)
	if previous.Name != current.Name {
		identity = markdown.FormatCodeSpan(previous.Name) + " is now " + identity
	}
	return identity + " at " + markdown.FormatCodeSpan(current.Location)
}

func describeSkillChange(previous Skill, current Skill) string {
	return identifySkillChange(previous, current) + ": " + compactText(current.Description)
}

func compactText(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

const Change agent.Kind = "environment_change"

type eventState struct {
	KnownEnvironment Snapshot `json:"known"`
	Current          Snapshot `json:"current"`
}

func BuildChangeEvent(knownEnvironment Snapshot, current Snapshot) (agent.Event, error) {
	state, err := json.Marshal(eventState{
		KnownEnvironment: canonicaliseSnapshot(knownEnvironment),
		Current:          canonicaliseSnapshot(current),
	})
	if err != nil {
		return agent.Event{}, err
	}
	return agent.Event{Kind: Change, State: state}, nil
}

func decodeEvent(event agent.Event) (eventState, error) {
	var state eventState
	if err := json.Unmarshal(event.State, &state); err != nil {
		return eventState{}, err
	}
	state.KnownEnvironment = canonicaliseSnapshot(state.KnownEnvironment)
	state.Current = canonicaliseSnapshot(state.Current)
	return state, nil
}

func FindLastRecorded(events []agent.Event) (Snapshot, bool) {
	return access.FindLastRecorded(events, Change, func(event agent.Event) (Snapshot, error) {
		state, err := decodeEvent(event)
		return state.Current, err
	})
}

func FormatNotices(event agent.Event) ([]string, bool) {
	return formatNotices(event, userSkillWording)
}

const modelIntroduction = "The session environment changed since this conversation last ran. This is what changed:"

func FormatModelNotices(event agent.Event) ([]string, bool) {
	modelNotices, isSaid := formatNotices(event, modelSkillWording)
	if !isSaid {
		return nil, false
	}
	return append([]string{modelIntroduction}, modelNotices...), true
}

func formatNotices(event agent.Event, wording skillWording) ([]string, bool) {
	if event.Kind != Change {
		return nil, false
	}
	state, err := decodeEvent(event)
	if err != nil {
		return nil, false
	}
	changeDescriptions := formatChangeNotices(state.KnownEnvironment, state.Current, wording)
	return changeDescriptions, len(changeDescriptions) > 0
}

func areSandboxesEqual(left Sandbox, right Sandbox) bool {
	return slices.Equal(left.DeniedPaths, right.DeniedPaths) &&
		slices.Equal(left.ReadPaths, right.ReadPaths) &&
		slices.Equal(left.WritePaths, right.WritePaths) &&
		slices.Equal(left.ExecutablePaths, right.ExecutablePaths) &&
		slices.Equal(left.PathDirectories, right.PathDirectories) &&
		slices.Equal(left.HomePaths, right.HomePaths)
}

func Summarise(event agent.Event) (string, bool) {
	if event.Kind != Change {
		return "", false
	}
	state, err := decodeEvent(event)
	if err != nil {
		return "", false
	}

	var subjects []string
	if !areSandboxesEqual(state.KnownEnvironment.Sandbox, state.Current.Sandbox) {
		subjects = append(subjects, "sandbox")
	}
	if !slices.Equal(state.KnownEnvironment.Skills, state.Current.Skills) {
		subjects = append(subjects, "skills")
	}
	if state.KnownEnvironment.IsRepository != state.Current.IsRepository {
		subjects = append(subjects, "repository")
	}
	if state.KnownEnvironment.PortHostname != state.Current.PortHostname {
		subjects = append(subjects, "port hostname")
	}
	if state.KnownEnvironment.WireLogPath != state.Current.WireLogPath {
		subjects = append(subjects, "wire log path")
	}
	return strings.Join(subjects, ", "), len(subjects) > 0
}
