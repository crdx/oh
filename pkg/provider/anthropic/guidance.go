package anthropic

import (
	_ "embed"
	"strings"
)

//go:embed guidance/guidance.md
var guidance string

func GetGuidance() string {
	return strings.TrimSpace(guidance)
}

func (self *Client) GetGuidance() string {
	return GetGuidance()
}
