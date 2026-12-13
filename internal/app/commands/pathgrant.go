package commands

import (
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/modal"
	"crdx.org/oh/internal/app/pathgrant"
	"crdx.org/oh/internal/app/portgrant"
	"crdx.org/oh/internal/app/revocation"
	"crdx.org/oh/internal/app/shell"
	"crdx.org/oh/internal/app/slash"
	"crdx.org/oh/internal/app/style"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/question"
)

type PathGrants struct {
	Permanent      []shell.ScopedPathGrant
	DenyPatterns   []string
	Grant          func(path string, access pathgrant.Access) (agent.Event, error)
	Revoke         func(path string) (agent.Event, error)
	Resolve        func(path string) (string, error)
	GetCurrent     func() []pathgrant.Grant
	GetPermanent   func() []shell.ScopedPathGrant
	GetCurrentCaps func() caps.Set
}

func (self PathGrants) isConfigured() bool {
	return self.Grant != nil && self.Revoke != nil && self.GetCurrent != nil
}

func (self PathGrants) getPermanent() []shell.ScopedPathGrant {
	if self.GetPermanent != nil {
		return self.GetPermanent()
	}
	return slices.Clone(self.Permanent)
}

func (self PathGrants) getCurrentCaps() caps.Set {
	if self.GetCurrentCaps != nil {
		return self.GetCurrentCaps()
	}
	return caps.All()
}

func pathGrantCommands(
	grants PathGrants,
	forwards Forwards,
	broker *question.Broker,
) []slash.Command {
	return []slash.Command{
		forwardCommand(forwards),
		grantCommand(grants),
		grantsCommand(grants, forwards, broker),
	}
}

func forwardCommand(forwards Forwards) slash.Command {
	return slash.Command{
		Name:        "forward",
		Description: tr.ForwardDescription,
		Run: func(context slash.Context, arguments slash.Arguments) error {
			port, err := portgrant.ParsePort(arguments.Text)
			if err != nil {
				return slash.Usage()
			}
			if !forwards.isConfigured() {
				return errors.New("a forwarded port needs the sandbox's own network, which this session does not have")
			}
			event, err := forwards.Forward(port)
			if err != nil {
				return err
			}
			context.Emit(event)
			return nil
		},
	}.WithArgumentUsage("<port>")
}

func grantCommand(grants PathGrants) slash.Command {
	return slash.Command{
		Name:        "grant",
		Description: tr.GrantDescription,
		Run: func(context slash.Context, arguments slash.Arguments) error {
			accessText, pathText, _ := strings.Cut(arguments.Text, " ")
			paths, isWellFormed := slash.QuotedFields(pathText)
			if !isWellFormed || len(paths) == 0 {
				return slash.Usage()
			}

			access, err := shell.ParseAccess(strings.TrimSpace(accessText))
			if err != nil || !pathgrant.IsTemporaryAccess(access) {
				return slash.Usage()
			}
			var failures []string
			for _, path := range distinct(paths) {
				event, err := grants.Grant(path, access)
				if err != nil {
					failures = append(failures, err.Error())
					continue
				}
				context.Emit(event)
			}
			if len(failures) > 0 {
				return errors.New(strings.Join(failures, "; "))
			}
			return nil
		},
	}.
		WithFixedChoices(
			slash.ArgumentChoice{Text: pathgrant.ReadAccess.Flags(), Detail: tr.GrantReadAccess},
			slash.ArgumentChoice{Text: (pathgrant.ReadAccess | pathgrant.WriteAccess).Flags(), Detail: tr.GrantWriteAccess},
		).
		WithPathArgumentAfterMatching(isGrantAccess).
		WithArgumentUsage(pathgrant.GrantUsage).
		WithCompletionUsage("<access> <path>...")
}

func isGrantAccess(argument string) bool {
	access, err := shell.ParseAccess(argument)
	return err == nil && pathgrant.IsTemporaryAccess(access)
}

func grantsCommand(grants PathGrants, forwards Forwards, broker *question.Broker) slash.Command {
	return slash.Command{
		Name:        "grants",
		Description: tr.GrantsDescription,
		Run: func(context slash.Context, arguments slash.Arguments) error {
			if len(arguments.Fields) != 0 {
				return slash.Usage()
			}
			return modal.ShowLive(context.Dialog, func() (modal.Content, error) {
				return modal.Listing(tr.GrantsDialogTitle, tr.NoGrants,
					pathSection(effectivePathGrants(grants)),
					deniedSection(grants),
					forwardedSection(forwards),
					approvalSection(broker),
				), nil
			})
		},
	}
}

func revokeCommand(registry *revocation.Registry) slash.Command {
	return slash.Command{
		Name:        "revoke",
		Description: tr.RevokeDescription,
		Run: func(context slash.Context, arguments slash.Arguments) error {
			if arguments.Text == "" {
				return slash.Usage()
			}
			targets, err := registry.Targets()
			if err != nil {
				return err
			}
			subjects, isWellFormed := revokedSubjects(targets, arguments)
			if !isWellFormed {
				return slash.Usage()
			}
			var failures []string
			for _, subject := range subjects {
				result, err := registry.Revoke(subject)
				if err != nil {
					failures = append(failures, err.Error())
					continue
				}
				for _, event := range result.Events {
					context.Emit(event)
				}
				if result.Message != "" {
					context.Success(result.Message)
				}
			}
			if len(failures) > 0 {
				return errors.New(strings.Join(failures, "; "))
			}
			return nil
		},
	}.
		WithListedChoices(func() []slash.ArgumentChoice { return revocableChoices(registry) }).
		WithManyArguments().
		WithArgumentUsage("<target>...")
}

func revokedSubjects(
	targets []revocation.Target,
	arguments slash.Arguments,
) ([]string, bool) {
	if slices.ContainsFunc(targets, func(target revocation.Target) bool { return target.Key == arguments.Text }) {
		return []string{arguments.Text}, true
	}

	fields, isWellFormed := slash.QuotedFields(arguments.Text)
	return distinct(fields), isWellFormed
}

func distinct(values []string) []string {
	distinctValues := make([]string, 0, len(values))
	for _, value := range values {
		if !slices.Contains(distinctValues, value) {
			distinctValues = append(distinctValues, value)
		}
	}
	return distinctValues
}

func revocableChoices(registry *revocation.Registry) []slash.ArgumentChoice {
	targets, err := registry.Targets()
	if err != nil {
		return nil
	}
	choices := make([]slash.ArgumentChoice, len(targets))
	for i, target := range targets {
		choices[i] = slash.ArgumentChoice{Text: target.Key, Detail: target.Description}
	}
	return choices
}

type effectivePathGrant struct {
	path    string
	access  pathgrant.Access
	sources []shell.GrantKind
}

func effectivePathGrants(grants PathGrants) []effectivePathGrant {
	permanent := grants.getPermanent()
	temporary := grants.GetCurrent()
	allGrants := slices.Clone(permanent)
	for _, grant := range temporary {
		access := grant.Access
		if grants.getCurrentCaps().Has(caps.Shell) {
			access |= shell.ExecAccess
		}
		allGrants = append(allGrants, shell.ScopedPathGrant{
			Path: grant.Path, Access: access, Kind: shell.TemporaryGrant,
		})
	}

	byPath := make(map[string]effectivePathGrant, len(allGrants))
	for _, grant := range allGrants {
		effective := byPath[grant.Path]
		effective.path = grant.Path
		effective.access |= grant.Access
		if !slices.Contains(effective.sources, grant.Kind) {
			effective.sources = append(effective.sources, grant.Kind)
		}
		byPath[grant.Path] = effective
	}

	paths := slices.Sorted(maps.Keys(byPath))
	effectiveGrants := make([]effectivePathGrant, 0, len(paths))
	for _, path := range paths {
		effectiveGrants = append(effectiveGrants, byPath[path])
	}
	return effectiveGrants
}

func deniedSection(grants PathGrants) modal.Section {
	section := modal.Section{Heading: tr.DeniedHeading}
	if len(grants.DenyPatterns) > 0 {
		section.Add(strings.Join(grants.DenyPatterns, ", "))
	}
	return section
}

func forwardedSection(forwards Forwards) modal.Section {
	section := modal.Section{Heading: tr.ForwardedHeading}
	if forwards.isConfigured() {
		for _, port := range forwards.GetCurrent() {
			section.Add(style.Accent(strconv.FormatUint(uint64(port), 10)) + " → " + forwards.GetURL(port))
		}
	}
	return section
}

type pathGrantGroup struct {
	access  pathgrant.Access
	sources string
	paths   []string
}

func pathSection(grants []effectivePathGrant) modal.Section {
	section := modal.Section{Heading: tr.PathsHeading}
	for _, group := range groupPathGrants(grants) {
		section.Add(group.access.Flags(), group.sources, strings.Join(compactPaths(group.paths), " "))
	}
	return section
}

func groupPathGrants(grants []effectivePathGrant) []pathGrantGroup {
	groupsByKey := make(map[string]pathGrantGroup)
	for _, grant := range grants {
		sources := make([]string, 0, len(grant.sources))
		for _, source := range grant.sources {
			sources = append(sources, string(source))
		}
		sourceText := strings.Join(sources, " + ")
		key := sourceText + "\x00" + grant.access.Flags()
		group := groupsByKey[key]
		group.access = grant.access
		group.sources = sourceText
		group.paths = append(group.paths, grant.path)
		groupsByKey[key] = group
	}

	keys := slices.Sorted(maps.Keys(groupsByKey))
	groups := make([]pathGrantGroup, 0, len(keys))
	for _, key := range keys {
		group := groupsByKey[key]
		slices.Sort(group.paths)
		groups = append(groups, group)
	}
	return groups
}

func compactPaths(paths []string) []string {
	pathsByParent := make(map[string][]string)
	for _, path := range paths {
		parent := filepath.Dir(path)
		pathsByParent[parent] = append(pathsByParent[parent], filepath.Base(path))
	}

	parents := slices.Sorted(maps.Keys(pathsByParent))
	compactedPaths := make([]string, 0, len(parents))
	for _, parent := range parents {
		names := pathsByParent[parent]
		slices.Sort(names)
		if len(names) == 1 || !canUsePathBraces(names) {
			for _, name := range names {
				compactedPaths = append(compactedPaths, filepath.Join(parent, name))
			}
			continue
		}
		compactedPaths = append(compactedPaths, filepath.Join(parent, "{"+strings.Join(names, ",")+"}"))
	}
	return compactedPaths
}

func canUsePathBraces(names []string) bool {
	return !slices.ContainsFunc(names, func(name string) bool {
		return strings.ContainsAny(name, "{},")
	})
}
