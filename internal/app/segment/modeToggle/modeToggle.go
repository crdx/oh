package modeToggle

import (
	"strings"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/segment"
	"crdx.org/oh/pkg/ui/style"
)

const gap = " "

type state struct {
	getGrantedCaps  func() caps.Set
	isPrefixPending func() bool
	getGroupStatus  func() caps.GroupStatus
	isUnconfined    bool
}

func New(
	getGrantedCaps func() caps.Set,
	isPrefixPending func() bool,
	getGroupStatus ...func() caps.GroupStatus,
) segment.Factory {
	groups := func() caps.GroupStatus { return caps.GroupStatus{} }
	if len(getGroupStatus) > 0 && getGroupStatus[0] != nil {
		groups = getGroupStatus[0]
	}

	return buildFactory(state{
		getGrantedCaps:  getGrantedCaps,
		isPrefixPending: isPrefixPending,
		getGroupStatus:  groups,
	})
}

func NewUnconfined(
	getGrantedCaps func() caps.Set,
	isPrefixPending func() bool,
	getGroupStatus func() caps.GroupStatus,
) segment.Factory {
	return buildFactory(state{
		getGrantedCaps:  getGrantedCaps,
		isPrefixPending: isPrefixPending,
		getGroupStatus:  getGroupStatus,
		isUnconfined:    true,
	})
}

func buildFactory(segmentState state) segment.Factory {
	return func(segment.Options) (segment.Segment, error) {
		return segmentState, nil
	}
}

func (self state) Render(segment.Context) string {
	grantedCaps := self.getGrantedCaps()
	isPrefixPending := self.isPrefixPending()

	if self.isUnconfined {
		return self.renderLetter(caps.Subagents, grantedCaps.Has(caps.Subagents), style.Subagents, isPrefixPending) +
			self.renderLetter(caps.Lookup, grantedCaps.Has(caps.Lookup), style.Lookup, isPrefixPending) +
			self.renderGroupLetters(isPrefixPending)
	}

	renderedMode := self.renderLetter(caps.Read, true, style.Read, isPrefixPending) +
		self.renderLetter(
			caps.Shell,
			grantedCaps.Has(caps.Shell),
			style.ExecWhenWritable(grantedCaps.CanChangeFiles()),
			isPrefixPending,
		) +
		self.renderLetter(caps.Write, grantedCaps.Has(caps.Write), style.Write, isPrefixPending) +
		gap +
		self.renderLetter(caps.Subagents, grantedCaps.Has(caps.Subagents), style.Subagents, isPrefixPending) +
		self.renderLetter(caps.Network, grantedCaps.Has(caps.Network), style.Network, isPrefixPending) +
		self.renderLetter(caps.Lookup, grantedCaps.Has(caps.Lookup), style.Lookup, isPrefixPending) +
		self.renderLetter(caps.Git, grantedCaps.Has(caps.Git), style.Git, isPrefixPending)

	return renderedMode + self.renderGroupLetters(isPrefixPending)
}

func (self state) renderGroupLetters(isPrefixPending bool) string {
	groups := self.getGroupStatus()
	if groups.Flags == "" {
		return ""
	}
	var groupLetters strings.Builder
	groupLetters.WriteString(gap)
	for _, flag := range groups.Flags {
		groupLetters.WriteString(self.renderGroupLetter(string(flag), groups.Has(string(flag)), isPrefixPending))
	}
	return groupLetters.String()
}

func (self state) renderGroupLetter(flag string, isGranted bool, isPrefixPending bool) string {
	paint := style.Info
	if !isGranted {
		paint = style.Dim
	}
	if isPrefixPending {
		return style.PendingPrefix(paint(flag))
	}
	return paint(flag)
}

func (self state) renderLetter(caps caps.Set, isGranted bool, paint style.Style, isPrefixPending bool) string {
	if !isGranted {
		paint = style.Dim
	}

	if isPrefixPending {
		return style.PendingPrefix(paint(caps.GetFlag()))
	}

	return paint(caps.GetFlag())
}
