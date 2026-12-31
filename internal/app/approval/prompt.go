package approval

import (
	"cmp"
	"fmt"
	"net"
	"slices"
	"strings"

	"golang.org/x/net/publicsuffix"

	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/tool/protocol"
)

type Prompt struct {
	Key    string
	Label  string
	Intent string
	Detail string
	Fields []protocol.Field
	Denial string

	kind    detailKind
	choices []Choice
}

func ForProject(settings []string) Prompt {
	return Prompt{
		Label:   tr.ProjectGrantsQuestion,
		Detail:  strings.Join(settings, "\n"),
		kind:    settingDetail,
		choices: []Choice{Deny, Allow, AllowOnce},
	}
}

func ForLookup(query string, intent string) Prompt {
	return Prompt{
		Key:    formatToolKey("lookup"),
		Label:  tr.LookupQuestion,
		Intent: intent,
		Detail: query,
		kind:   queryDetail,
	}
}

func ForFetch(address string, host string, port string) Prompt {
	prompt := forDestination(host, port)
	prompt.Detail = strutil.MakePrintable(address)
	return prompt
}

func ForDestination(command string, intent string, host string, port string) Prompt {
	prompt := forDestination(host, port)
	prompt.Intent = intent
	prompt.Detail = strutil.MakeLinesPrintable(strings.Join(findAddresses(command, host, port), "\n"))
	return prompt
}

func forDestination(host string, port string) Prompt {
	destination := findDomain(host)
	if port != defaultPorts["https"] {
		destination = net.JoinHostPort(destination, port)
	}
	return Prompt{
		Key:    "proxy:" + destination,
		Label:  fmt.Sprintf(tr.DestinationQuestion, destination),
		Denial: denied + " " + destination,
		kind:   addressDetail,
	}
}

func findDomain(host string) string {
	suffix, isManaged := publicsuffix.PublicSuffix(host)
	isListed := isManaged || strings.Contains(suffix, ".")
	domain, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil || !isListed {
		return host
	}
	return domain
}

func ForTool(name string, intent string, request protocol.Approval) Prompt {
	if slices.ContainsFunc(request.Fields, func(field protocol.Field) bool { return field.IsDocument }) {
		intent = ""
	}
	return Prompt{
		Key:    formatToolKey(name),
		Label:  cmp.Or(strutil.Flatten(request.Question), fmt.Sprintf(tr.CustomToolQuestion, name)),
		Intent: intent,
		Detail: strings.Trim(strutil.MakeLinesPrintable(request.Text), " \n"),
		Fields: request.Fields,
	}
}

func formatToolKey(name string) string { return "tool:" + name }

func (self Prompt) listChoices() []Choice {
	switch {
	case len(self.choices) > 0:
		return self.choices
	case self.Key == "":
		return []Choice{Deny, Allow}
	default:
		return []Choice{Deny, Allow, AllowForMinutes, AllowForSession}
	}
}

func (self Prompt) collectValues() map[string]string {
	values := make(map[string]string, len(self.Fields))
	for _, field := range self.Fields {
		values[field.Name] = field.Value
	}
	return values
}
