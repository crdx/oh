package approval

import (
	"net/url"
	"slices"
	"strings"

	"crdx.org/oh/internal/app/call"
	"crdx.org/oh/internal/app/link"
	"crdx.org/oh/internal/app/markdown"
	"crdx.org/oh/pkg/ui/style"
)

type detailKind int

const (
	textDetail detailKind = iota
	queryDetail
	addressDetail
	settingDetail
)

const settingLanguage = "toml"

var defaultPorts = map[string]string{"http": "80", "https": "443", "ws": "80", "wss": "443"}

func (self detailKind) getMark() string {
	return [...]string{
		textDetail:    "•",
		queryDetail:   "?",
		addressDetail: "→",
		settingDetail: "+",
	}[self]
}

func (self detailKind) isList() bool { return self == addressDetail || self == settingDetail }

func (self detailKind) draw(detail string, columns int, roots link.Roots) []string {
	if detail == "" {
		return nil
	}
	if self == settingDetail {
		detail = markdown.HighlightText(detail, settingLanguage)
	}

	mark := style.Subject(self.getMark())
	lines := strings.Split(detail, "\n")
	if self == textDetail {
		lines = renderLinkedLines(detail, roots)
	}
	if !self.isList() {
		return call.RenderGutterRows(mark, lines, max(columns, 1))
	}
	var rows []string
	for _, line := range lines {
		rows = append(rows, call.RenderGutterRows(mark, []string{line}, max(columns, 1))...)
	}
	return rows
}

func renderLinkedLines(text string, roots link.Roots) []string {
	lines := strings.Split(text, "\n")
	for index, line := range lines {
		lines[index] = link.Render(line, roots)
	}
	return lines
}

func findAddresses(command string, host string, port string) []string {
	var addresses []string
	for _, bounds := range link.FindAddresses(command) {
		address := command[bounds.Begin:bounds.End]
		if leadsTo(address, host, port) && !slices.Contains(addresses, address) {
			addresses = append(addresses, address)
		}
	}
	return addresses
}

func leadsTo(address string, host string, port string) bool {
	target, err := url.Parse(address)
	if err != nil || !strings.EqualFold(target.Hostname(), host) {
		return false
	}
	if target.Port() != "" {
		return target.Port() == port
	}
	return defaultPorts[target.Scheme] == port
}
