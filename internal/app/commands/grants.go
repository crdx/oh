package commands

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"crdx.org/oh/internal/app/approval"
	"crdx.org/oh/internal/app/pathgrant"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/ui/document"
	"crdx.org/oh/pkg/ui/explorer"
	"crdx.org/oh/pkg/ui/overlay"
	"crdx.org/oh/pkg/ui/style"
)

const (
	pathGroupKeyPrefix = "path\x00"
	deniedKey          = "denied"
	forwardKeyPrefix   = "port\x00"
	approvalKeyPrefix  = "approval\x00"
)

type pathGrantGroup struct {
	access  pathgrant.Access
	sources string
	paths   []string
}

func (self pathGrantGroup) key() string {
	return pathGroupKeyPrefix + self.access.Flags() + "\x00" + self.sources
}

func grantsDialog(grants PathGrants, forwards Forwards, broker *approval.Broker) *explorer.View {
	return explorer.New(explorer.Options{
		Title: tr.GrantsDialogTitle,
		Empty: tr.NoGrants,
		Items: func() []explorer.Item { return grantItems(grants, forwards, broker) },
		Open: func(key string) overlay.Content {
			return document.Live(func() (document.Content, error) { return grantPane(grants, forwards, broker, key), nil })
		},
	})
}

func grantItems(grants PathGrants, forwards Forwards, broker *approval.Broker) []explorer.Item {
	var items []explorer.Item

	groups := groupPathGrants(effectivePathGrants(grants))
	flagsWidth := 0
	for _, group := range groups {
		flagsWidth = max(flagsWidth, len(group.access.Flags()))
	}
	for _, group := range groups {
		flags := group.access.Flags()
		items = append(items, explorer.Item{
			Key:     group.key(),
			Heading: tr.PathsHeading,
			Label:   flags + strings.Repeat(" ", flagsWidth-len(flags)+2) + group.sources,
			Title:   flags + " " + group.sources,
		})
	}

	if len(grants.DeniedPaths) > 0 {
		items = append(items, explorer.Item{
			Key:     deniedKey,
			Heading: tr.DeniedHeading,
			Label:   util.Plural(len(grants.DeniedPaths), tr.DeniedPathNoun),
		})
	}

	if forwards.isConfigured() {
		for _, port := range forwards.GetCurrent() {
			items = append(items, explorer.Item{
				Key:     forwardKeyPrefix + strconv.FormatUint(uint64(port), 10),
				Heading: tr.ForwardedHeading,
				Label:   strconv.FormatUint(uint64(port), 10),
			})
		}
	}

	for _, memory := range broker.Remembered() {
		var status string
		if !memory.ExpiresAt.IsZero() {
			status = style.Dim(util.CompactDuration(remainingTime(memory)))
		}
		items = append(items, explorer.Item{
			Key:     approvalKeyPrefix + memory.Key,
			Heading: tr.ApprovedHeading,
			Label:   memory.Key,
			Status:  status,
		})
	}

	return items
}

func grantPane(grants PathGrants, forwards Forwards, broker *approval.Broker, key string) document.Content {
	switch {
	case strings.HasPrefix(key, pathGroupKeyPrefix):
		for _, group := range groupPathGrants(effectivePathGrants(grants)) {
			if group.key() == key {
				return document.Content{Body: document.Text(strings.Join(group.paths, "\n"))}
			}
		}
	case key == deniedKey:
		return document.Content{Body: document.Text(strings.Join(grants.DeniedPaths, "\n"))}
	case strings.HasPrefix(key, forwardKeyPrefix):
		port, err := strconv.ParseUint(strings.TrimPrefix(key, forwardKeyPrefix), 10, 16)
		if err == nil && forwards.isConfigured() {
			return document.Content{Body: document.Text(forwards.GetURL(uint16(port)))}
		}
	case strings.HasPrefix(key, approvalKeyPrefix):
		for _, memory := range broker.Remembered() {
			if approvalKeyPrefix+memory.Key == key {
				return document.Content{Body: document.Text(memory.Choice.String() + "\n" + style.Subtle(approvalLifetime(memory)))}
			}
		}
	}
	return document.Content{}
}

func remainingTime(memory approval.Approval) time.Duration {
	return max(time.Until(memory.ExpiresAt), time.Second).Round(time.Second)
}

func approvalLifetime(memory approval.Approval) string {
	if memory.ExpiresAt.IsZero() {
		return tr.UntilQuitLifetime
	}
	return fmt.Sprintf(tr.RemainingLifetime, util.CompactDuration(remainingTime(memory)))
}
