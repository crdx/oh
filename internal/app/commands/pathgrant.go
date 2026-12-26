package commands

import (
	"errors"
	"maps"
	"slices"
	"strings"

	"crdx.org/oh/internal/app/approval"
	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/pathgrant"
	"crdx.org/oh/internal/app/portgrant"
	"crdx.org/oh/internal/app/revocation"
	"crdx.org/oh/internal/app/shell"
	"crdx.org/oh/internal/app/slash"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/agent"
)

type PathGrants struct {
	Permanent      []shell.ScopedPathGrant
	DeniedPaths    []string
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
	return caps.GetAll()
}

func buildPathGrantCommands(
	grants PathGrants,
	forwards Forwards,
	broker *approval.Broker,
) []slash.Command {
	return []slash.Command{
		buildForwardCommand(forwards),
		buildGrantCommand(grants),
		buildGrantsCommand(grants, forwards, broker),
	}
}

func buildForwardCommand(forwards Forwards) slash.Command {
	return slash.Command{
		Name:        "forward",
		Description: tr.ForwardDescription,
		Run: func(context slash.Context, arguments slash.Arguments) error {
			port, err := portgrant.ParsePort(arguments.Text)
			if err != nil {
				return slash.BuildUsageError()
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

func buildGrantCommand(grants PathGrants) slash.Command {
	return slash.Command{
		Name:        "grant",
		Description: tr.GrantDescription,
		Run: func(context slash.Context, arguments slash.Arguments) error {
			accessText, pathText, _ := strings.Cut(arguments.Text, " ")
			paths, isWellFormed := slash.SplitQuotedFields(pathText)
			if !isWellFormed || len(paths) == 0 {
				return slash.BuildUsageError()
			}

			access, err := shell.ParseAccess(strings.TrimSpace(accessText))
			if err != nil || !pathgrant.IsTemporaryAccess(access) {
				return slash.BuildUsageError()
			}
			var failures []string
			for _, path := range deduplicate(paths) {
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
			slash.ArgumentChoice{Text: pathgrant.ReadAccess.FormatFlags(), Detail: tr.GrantReadAccess},
			slash.ArgumentChoice{Text: (pathgrant.ReadAccess | pathgrant.WriteAccess).FormatFlags(), Detail: tr.GrantWriteAccess},
		).
		WithPathArgumentAfterMatching(isGrantAccess).
		WithArgumentUsage(pathgrant.GrantUsage).
		WithCompletionUsage("<access> <path>...")
}

func isGrantAccess(argument string) bool {
	access, err := shell.ParseAccess(argument)
	return err == nil && pathgrant.IsTemporaryAccess(access)
}

func buildGrantsCommand(grants PathGrants, forwards Forwards, broker *approval.Broker) slash.Command {
	return slash.Command{
		Name:        "grants",
		Description: tr.GrantsDescription,
		Run: func(context slash.Context, arguments slash.Arguments) error {
			if len(arguments.Fields) != 0 {
				return slash.BuildUsageError()
			}
			context.OpenDialog(buildGrantsDialog(grants, forwards, broker))
			return nil
		},
	}
}

func buildRevokeCommand(registry *revocation.Registry) slash.Command {
	return slash.Command{
		Name:        "revoke",
		Description: tr.RevokeDescription,
		Run: func(context slash.Context, arguments slash.Arguments) error {
			if arguments.Text == "" {
				return slash.BuildUsageError()
			}
			targets, err := registry.ListTargets()
			if err != nil {
				return err
			}
			subjects, isWellFormed := resolveRevokedSubjects(targets, arguments)
			if !isWellFormed {
				return slash.BuildUsageError()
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
					context.ShowSuccess(result.Message)
				}
			}
			if len(failures) > 0 {
				return errors.New(strings.Join(failures, "; "))
			}
			return nil
		},
	}.
		WithListedChoices(func() []slash.ArgumentChoice { return listRevocableChoices(registry) }).
		WithManyArguments().
		WithArgumentUsage("<target>...")
}

func resolveRevokedSubjects(
	targets []revocation.Target,
	arguments slash.Arguments,
) ([]string, bool) {
	if slices.ContainsFunc(targets, func(target revocation.Target) bool { return target.Key == arguments.Text }) {
		return []string{arguments.Text}, true
	}

	fields, isWellFormed := slash.SplitQuotedFields(arguments.Text)
	return deduplicate(fields), isWellFormed
}

func deduplicate(values []string) []string {
	distinctValues := make([]string, 0, len(values))
	for _, value := range values {
		if !slices.Contains(distinctValues, value) {
			distinctValues = append(distinctValues, value)
		}
	}
	return distinctValues
}

func listRevocableChoices(registry *revocation.Registry) []slash.ArgumentChoice {
	targets, err := registry.ListTargets()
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

func listEffectivePathGrants(grants PathGrants) []effectivePathGrant {
	permanent := grants.getPermanent()
	temporary := grants.GetCurrent()
	allGrants := slices.Clone(permanent)
	for _, grant := range temporary {
		access := grant.Access
		if grants.getCurrentCaps().Has(caps.Shell) {
			access |= shell.ExecAccess
		}
		allGrants = append(allGrants, shell.ScopedPathGrant{
			Path:   grant.Path,
			Access: access,
			Kind:   shell.TemporaryGrant,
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

func groupPathGrants(grants []effectivePathGrant) []pathGrantGroup {
	groupsByKey := make(map[string]pathGrantGroup)
	for _, grant := range grants {
		sources := make([]string, 0, len(grant.sources))
		for _, source := range grant.sources {
			sources = append(sources, string(source))
		}
		sourceText := strings.Join(sources, " + ")
		key := sourceText + "\x00" + grant.access.FormatFlags()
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
