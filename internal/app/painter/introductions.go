package painter

import (
	"crdx.org/oh/internal/app/subagentrecord"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/toolbox/subagent"
)

type Introductions struct {
	intents map[string]string
	aliases map[string]string
}

func NewIntroductions() *Introductions {
	return &Introductions{intents: map[string]string{}, aliases: map[string]string{}}
}

func (self *Introductions) Forget() {
	clear(self.intents)
	clear(self.aliases)
}

func (self *Introductions) Introduce(name string, intent string) {
	if name != "" && intent != "" {
		self.intents[name] = intent
	}
}

func (self *Introductions) GetSubagentAlias(name string) string {
	if self == nil {
		return ""
	}
	return self.aliases[subagent.FormatMention(name)]
}

func (self *Introductions) GetSubagentIntent(name string) string {
	if self == nil {
		return ""
	}
	return strutil.Flatten(self.intents[subagent.FormatMention(name)])
}

func (self *Introductions) GetSubagentTitle(name string) string {
	return subagentrecord.FormatShortTitle(name, self.GetSubagentAlias(name))
}

func (self *Introductions) introduceAlias(name string, alias string) {
	if name != "" && alias != "" {
		self.aliases[name] = alias
	}
}

func (self *Introductions) recall(names []string) string {
	if len(names) != 1 {
		return ""
	}

	return self.intents[names[0]]
}
