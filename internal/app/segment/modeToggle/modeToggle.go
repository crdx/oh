package modeToggle

import (
	"strings"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/segment"
	"crdx.org/oh/internal/app/style"
)

const gap = " "

type state struct {
	getGrantedCaps    func() caps.Set
	getChangeableCaps func() caps.Set
	isPrefixPending   func() bool
	getGroupStatus    func() caps.GroupStatus
	isUnconfined      bool
}

func New(
	getGrantedCaps func() caps.Set,
	getChangeableCaps func() caps.Set,
	isPrefixPending func() bool,
	getGroupStatus ...func() caps.GroupStatus,
) segment.Factory {
	groups := func() caps.GroupStatus { return caps.GroupStatus{} }
	if len(getGroupStatus) > 0 && getGroupStatus[0] != nil {
		groups = getGroupStatus[0]
	}

	return factory(state{
		getGrantedCaps:    getGrantedCaps,
		getChangeableCaps: getChangeableCaps,
		isPrefixPending:   isPrefixPending,
		getGroupStatus:    groups,
	})
}

func NewUnconfined(
	getGrantedCaps func() caps.Set,
	isPrefixPending func() bool,
	getGroupStatus func() caps.GroupStatus,
) segment.Factory {
	return factory(state{
		getGrantedCaps:  getGrantedCaps,
		isPrefixPending: isPrefixPending,
		getGroupStatus:  getGroupStatus,
		isUnconfined:    true,
	})
}

func factory(segmentState state) segment.Factory {
	return func(segment.Options) (segment.Segment, error) {
		return segmentState, nil
	}
}

func (self state) Render(segment.Context) string {
	grantedCaps := self.getGrantedCaps()
	changeableCaps := self.changeable()
	isPrefixPending := self.isPrefixPending()

	if self.isUnconfined {
		return self.letter(caps.Subagents, changeableCaps, grantedCaps.Has(caps.Subagents), style.Subagents, isPrefixPending) +
			self.letter(caps.Lookup, changeableCaps, grantedCaps.Has(caps.Lookup), style.Lookup, isPrefixPending) +
			self.groupLetters(isPrefixPending)
	}

	files := self.letter(caps.Read, changeableCaps, true, style.Read, isPrefixPending) +
		self.letter(
			caps.Shell,
			changeableCaps,
			grantedCaps.Has(caps.Shell),
			style.ExecWhenWritable(grantedCaps.CanChangeFiles()),
			isPrefixPending,
		) +
		self.letter(caps.Write, changeableCaps, grantedCaps.Has(caps.Write), style.Write, isPrefixPending)

	reach := self.letter(caps.Subagents, changeableCaps, grantedCaps.Has(caps.Subagents), style.Subagents, isPrefixPending) +
		self.letter(caps.Network, changeableCaps, grantedCaps.Has(caps.Network), style.Network, isPrefixPending) +
		self.letter(caps.Lookup, changeableCaps, grantedCaps.Has(caps.Lookup), style.Lookup, isPrefixPending) +
		self.letter(caps.Git, changeableCaps, grantedCaps.Has(caps.Git), style.Git, isPrefixPending)

	return strings.Join(written(files, reach), gap) + self.groupLetters(isPrefixPending)
}

func written(groups ...string) []string {
	present := make([]string, 0, len(groups))
	for _, group := range groups {
		if group != "" {
			present = append(present, group)
		}
	}

	return present
}

func (self state) changeable() caps.Set {
	if self.getChangeableCaps == nil {
		return caps.All()
	}

	return self.getChangeableCaps()
}

func (self state) groupLetters(isPrefixPending bool) string {
	groups := self.getGroupStatus()
	if groups.Flags == "" {
		return ""
	}
	var groupLetters strings.Builder
	groupLetters.WriteString(gap)
	for _, flag := range groups.Flags {
		groupLetters.WriteString(self.groupLetter(string(flag), groups.Has(string(flag)), isPrefixPending))
	}
	return groupLetters.String()
}

func (self state) groupLetter(flag string, isGranted bool, isPrefixPending bool) string {
	paint := style.Info
	if !isGranted {
		paint = style.Dim
	}
	if isPrefixPending {
		return style.PendingPrefix(paint(flag))
	}
	return paint(flag)
}

func (self state) letter(
	whichCaps caps.Set,
	changeableCaps caps.Set,
	isGranted bool,
	paint style.Style,
	isPrefixPending bool,
) string {
	if !changeableCaps.Has(whichCaps) {
		return ""
	}

	if !isGranted {
		paint = style.Dim
	}

	if isPrefixPending {
		return style.PendingPrefix(paint(whichCaps.Flag()))
	}

	return paint(whichCaps.Flag())
}
