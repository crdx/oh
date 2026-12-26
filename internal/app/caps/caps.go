package caps

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"crdx.org/oh/internal/app/access"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/file"
)

type Set uint8

const (
	Read Set = 1 << iota
	Shell
	Write
	Git
	Lookup
	Network
	Subagents
)

var capsMap = []struct {
	flags Set
	label string
}{
	{Read, "r"},
	{Shell, "x"},
	{Write, "w"},
	{Subagents, "s"},
	{Network, "n"},
	{Lookup, "l"},
	{Git, "g"},
}

var AllFlags = GetAll().FormatFlags()

func GetUnconfined() Set {
	return Read | Shell | Write | Network | Git
}

func GetAll() Set {
	var allCaps Set

	for _, capability := range capsMap {
		allCaps |= capability.flags
	}

	return allCaps
}

func (self Set) FormatFlags() string {
	var out strings.Builder

	for _, capability := range capsMap {
		if self.Has(capability.flags) {
			out.WriteString(capability.label)
		}
	}

	return out.String()
}

func (self Set) Has(want Set) bool { return self&want == want }

func (self Set) CanChangeFiles() bool { return self.Has(Write) || self.Has(Git) }

func (self Set) GetFlag() string {
	for _, capability := range capsMap {
		if capability.flags == self {
			return capability.label
		}
	}

	return ""
}

func FindByFlag(flag string) (Set, bool) {
	for _, knownCap := range capsMap {
		if knownCap.label == flag {
			return knownCap.flags, true
		}
	}

	return 0, false
}

func DescribeFlag(flag string) string {
	if name, isBuiltIn := tr.CapabilityNames[flag]; isBuiltIn {
		return name
	}

	return fmt.Sprintf(tr.CustomCapability, flag)
}

func Parse(flags string) (Set, error) {
	grantedCaps, _, err := ParseWithGroups(flags, "")
	return grantedCaps, err
}

func ParseWithGroups(flags string, groupFlags string) (Set, string, error) {
	grantedCaps := Read
	grantedGroups := make(map[string]struct{})

	for _, flag := range flags {
		label := string(flag)
		if knownCap, found := FindByFlag(label); found {
			grantedCaps |= knownCap
			continue
		}
		if strings.Contains(groupFlags, label) {
			grantedGroups[label] = struct{}{}
			continue
		}

		return 0, "", fmt.Errorf(
			"unknown capability flag %q — must be one of %q",
			label,
			AllFlags+groupFlags,
		)
	}

	return grantedCaps, strings.Join(slices.Sorted(maps.Keys(grantedGroups)), ""), nil
}

func RefuseWrite(mode *Mode) func(name string) error {
	refuseGitWrite := RefuseGitWrite(mode)

	return func(name string) error {
		if file.InGitDir(name) {
			if err := refuseGitWrite(name); err != nil {
				return err
			}
			first, _, _ := strings.Cut(filepath.Clean(name), string(filepath.Separator))
			if first == ".git" && filepath.Clean(name) != ".git" {
				return nil
			}
		}

		if mode.GetCurrent().Has(Write) {
			return nil
		}

		return file.ErrReadOnly
	}
}

func RefuseGitWrite(mode *Mode) func(name string) error {
	return func(name string) error {
		if file.InGitDir(name) && !mode.GetCurrent().Has(Git) {
			return file.ErrGitDir
		}

		return nil
	}
}

type ToolGroups map[string][]string

func (self ToolGroups) Clone() ToolGroups {
	clonedGroups := make(ToolGroups, len(self))
	for flag, toolNames := range self {
		clonedGroups[flag] = slices.Clone(toolNames)
	}
	return clonedGroups
}

func (self ToolGroups) ListCustomFlags() string {
	var flags []string
	for flag := range self {
		if _, isBuiltIn := FindByFlag(flag); !isBuiltIn {
			flags = append(flags, flag)
		}
	}
	slices.Sort(flags)
	return strings.Join(flags, "")
}

func (self ToolGroups) GroupOf(toolName string) string {
	for flag, toolNames := range self {
		if slices.Contains(toolNames, toolName) {
			return flag
		}
	}
	return ""
}

func (self ToolGroups) Only(toolNames []string) ToolGroups {
	includedNames := make(map[string]struct{}, len(toolNames))
	for _, name := range toolNames {
		includedNames[name] = struct{}{}
	}

	filteredGroups := make(ToolGroups)
	for flag, groupedToolNames := range self {
		for _, name := range groupedToolNames {
			if _, isIncluded := includedNames[name]; isIncluded {
				filteredGroups[flag] = append(filteredGroups[flag], name)
			}
		}
	}
	return filteredGroups
}

type GroupStatus struct {
	Flags        string
	GrantedFlags string
}

func (self GroupStatus) Has(flag string) bool {
	return strings.Contains(self.GrantedFlags, flag)
}

type modeValue struct {
	caps          Set
	grantedGroups map[string]bool
	isUnconfined  bool
}

func (self modeValue) clone() modeValue {
	return modeValue{caps: self.caps, grantedGroups: maps.Clone(self.grantedGroups), isUnconfined: self.isUnconfined}
}

type Mode struct {
	state            *access.State[modeValue]
	toolGroups       ToolGroups
	activeToolGroups ToolGroups
}

func buildModeDefinition(toolGroups func() ToolGroups) access.Definition[modeValue] {
	return access.Definition[modeValue]{
		Clone: modeValue.clone,
		Describe: func(knownValue modeValue, current modeValue) string {
			groups := toolGroups()
			notices := formatChangeNotices(current.caps^knownValue.caps, current.caps, current.isUnconfined)
			for _, flag := range slices.Sorted(maps.Keys(groups)) {
				wasGranted := doesModeValueAllow(knownValue, flag)
				isGranted := doesModeValueAllow(current, flag)
				if wasGranted == isGranted {
					continue
				}
				notices = append(notices, formatToolAccessNotices(groups[flag], isGranted)...)
			}
			return strings.Join(notices, " ")
		},
	}
}

func doesModeValueAllow(value modeValue, flag string) bool {
	if namedCaps, isBuiltIn := FindByFlag(flag); isBuiltIn {
		return value.caps.Has(namedCaps)
	}
	return value.grantedGroups[flag]
}

func NewMode(currentCaps Set) *Mode {
	return NewModeWithGroups(currentCaps, "", nil)
}

func NewModeWithGroups(
	currentCaps Set,
	grantedGroups string,
	toolGroups ToolGroups,
	activeGroups ...ToolGroups,
) *Mode {
	value := modeValue{caps: currentCaps, grantedGroups: make(map[string]bool)}
	for _, flag := range grantedGroups {
		label := string(flag)
		if _, isKnown := toolGroups[label]; isKnown {
			value.grantedGroups[label] = true
		}
	}

	clonedGroups := toolGroups.Clone()
	clonedActiveGroups := clonedGroups
	if len(activeGroups) > 0 {
		clonedActiveGroups = activeGroups[0].Clone()
	}
	mode := &Mode{
		toolGroups:       clonedGroups,
		activeToolGroups: clonedActiveGroups,
	}
	mode.state = access.New(value, buildModeDefinition(func() ToolGroups { return mode.activeToolGroups }))
	return mode
}

func (self *Mode) GetCurrent() Set {
	return self.state.GetCurrent().caps
}

func (self *Mode) Toggle(whichCaps Set) {
	self.state.Change(func(current modeValue) modeValue {
		if current.isUnconfined {
			whichCaps &^= GetUnconfined()
		}
		current.caps ^= whichCaps
		return current
	})
}

func (self *Mode) Unconfine() Set {
	var newlyGrantedCaps Set
	self.state.Change(func(current modeValue) modeValue {
		newlyGrantedCaps = GetUnconfined() &^ current.caps
		current.caps |= GetUnconfined()
		current.isUnconfined = true
		return current
	})
	return newlyGrantedCaps
}

func (self *Mode) IsUnconfined() bool {
	return self.state.GetCurrent().isUnconfined
}

func (self *Mode) ToggleGroup(flag string) bool {
	if _, isBuiltIn := FindByFlag(flag); isBuiltIn {
		return false
	}
	if _, isKnown := self.activeToolGroups[flag]; !isKnown {
		return false
	}

	self.state.Change(func(current modeValue) modeValue {
		current.grantedGroups[flag] = !current.grantedGroups[flag]
		return current
	})
	return true
}

func (self *Mode) Allows(flag string) bool {
	return doesModeValueAllow(self.state.GetCurrent(), flag)
}

func (self *Mode) RestrictTools(toolNames []string) {
	self.activeToolGroups = self.toolGroups.Only(toolNames)
}

func (self *Mode) GetGroups() GroupStatus {
	return self.buildGroupStatus(self.state.GetCurrent(), self.activeToolGroups)
}

func (self *Mode) Peek() string {
	return self.state.Peek()
}

func (self *Mode) Inject() string {
	return self.state.Inject()
}

func (self *Mode) buildGroupStatus(current modeValue, toolGroups ToolGroups) GroupStatus {
	flags := toolGroups.ListCustomFlags()
	var grantedFlags strings.Builder
	for _, flag := range flags {
		if doesModeValueAllow(current, string(flag)) {
			grantedFlags.WriteRune(flag)
		}
	}
	return GroupStatus{Flags: flags, GrantedFlags: grantedFlags.String()}
}

func formatToolAccessNotices(toolNames []string, isGranted bool) []string {
	notices := make([]string, 0, len(toolNames))
	for _, name := range toolNames {
		state := "refused"
		if isGranted {
			state = "available"
		}
		notices = append(notices, fmt.Sprintf("The %s tool is now %s.", name, state))
	}
	return notices
}

func formatChangeNotices(changedCaps Set, currentCaps Set, isUnconfined bool) []string {
	var notices []string

	if changedCaps.Has(Write) {
		notices = append(notices, formatWorkspaceNotice(currentCaps.Has(Write)))
	}
	if changedCaps.Has(Shell) {
		notices = append(notices, formatShellNotice(currentCaps.Has(Shell)))
	}
	if changedCaps.Has(Network) {
		if !isUnconfined {
			notices = append(notices, formatProxyNotice(currentCaps.Has(Network)))
		}
		notices = append(notices, formatFetchNotice(currentCaps.Has(Network)))
	}
	if changedCaps.Has(Git) {
		notices = append(notices, formatRepositoryNotice(currentCaps.Has(Git)))
	}
	if changedCaps.Has(Lookup) {
		notices = append(notices, formatLookupNotice(currentCaps.Has(Lookup)))
	}
	if changedCaps.Has(Subagents) {
		notices = append(notices, formatSubagentsNotice(currentCaps.Has(Subagents)))
	}

	return notices
}

func formatWithdrawal(withdrawnCaps Set) string {
	switch {
	case withdrawnCaps.Has(Shell):
		return "bash tool refused"
	case withdrawnCaps.Has(Write):
		return "workspace made read-only"
	case withdrawnCaps.Has(Git):
		return "g withdrawn while it had write access"
	case withdrawnCaps.Has(Network):
		return "network withdrawn"
	case withdrawnCaps.Has(Lookup):
		return "lookup refused"
	case withdrawnCaps.Has(Read):
		return "read access withdrawn"
	default:
		return ""
	}
}

func formatWorkspaceNotice(isWritable bool) string {
	if isWritable {
		return "The workspace is now read-write."
	}

	return "The workspace is now read-only."
}

func formatShellNotice(isGranted bool) string {
	if isGranted {
		return "Bash is now available."
	}

	return "Bash is now refused."
}

func formatRepositoryNotice(isWritable bool) string {
	if isWritable {
		return ".git is now read-write."
	}

	return ".git is now read-only."
}

func formatLookupNotice(isGranted bool) string {
	if isGranted {
		return "Lookup can now access the internet."
	}

	return "Lookup is now refused."
}

func formatSubagentsNotice(isGranted bool) string {
	if isGranted {
		return "The subagent tool is now available."
	}

	return "The subagent tool is now refused."
}

func formatProxyNotice(isGranted bool) string {
	if isGranted {
		return "Bash may now use the network proxy."
	}

	return "Bash may no longer use the network proxy."
}

func formatFetchNotice(isGranted bool) string {
	if isGranted {
		return "Fetch can now access the internet."
	}

	return "Fetch is now refused."
}
