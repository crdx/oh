package approval

import (
	"cmp"
	"fmt"
	"net"
	"strings"

	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/tool/protocol"
)

const shellLanguage = "bash"

type Prompt struct {
	Key      string
	Label    string
	Intent   string
	Detail   string
	Language string
	Fields   []protocol.Field
	Denial   string
}

func ForLookup(query string) Prompt {
	return Prompt{Key: formatToolKey("lookup"), Label: tr.LookupQuestion, Detail: query}
}

func ForFetch(address string, host string, port string) Prompt {
	prompt := forDestination(host, port)
	prompt.Detail = address
	return prompt
}

func ForDestination(command string, intent string, host string, port string) Prompt {
	prompt := forDestination(host, port)
	prompt.Intent = intent
	prompt.Detail = command
	prompt.Language = shellLanguage
	return prompt
}

func forDestination(host string, port string) Prompt {
	destination := net.JoinHostPort(host, port)
	return Prompt{
		Key:    "proxy:" + destination,
		Label:  fmt.Sprintf(tr.DestinationQuestion, destination),
		Denial: denied + " " + destination,
	}
}

func ForTool(name string, request protocol.Approval) Prompt {
	return Prompt{
		Key:    formatToolKey(name),
		Label:  cmp.Or(strutil.Flatten(request.Question), fmt.Sprintf(tr.CustomToolQuestion, name)),
		Detail: strings.Trim(strutil.MakeLinesPrintable(request.Text), " \n"),
		Fields: request.Fields,
	}
}

func formatToolKey(name string) string { return "tool:" + name }

func (self Prompt) listChoices() []Choice {
	if self.Key == "" {
		return []Choice{Deny, Allow}
	}
	return []Choice{Deny, Allow, AllowForMinutes, AllowForSession}
}

func (self Prompt) collectValues() map[string]string {
	values := make(map[string]string, len(self.Fields))
	for _, field := range self.Fields {
		values[field.Name] = field.Value
	}
	return values
}
