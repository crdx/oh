package startup

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"crdx.org/oh/internal/app/style"
	"crdx.org/oh/internal/app/width"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/session"
)

type Timing struct {
	startedAt time.Time
}

func NewTiming() *Timing {
	return &Timing{startedAt: time.Now()}
}

func (self *Timing) Elapsed() time.Duration {
	return time.Since(self.startedAt)
}

func (self *Timing) Wait(run func()) {
	waitedFrom := time.Now()
	run()
	self.startedAt = self.startedAt.Add(time.Since(waitedFrom))
}

type LocalConfig struct {
	Name     string   `json:"name,omitempty"`
	Settings []string `json:"settings,omitempty"`
}

type Info struct {
	Session       string       `json:"session,omitempty"`
	ReadyAt       time.Time    `json:"ready_at,omitzero"`
	PromptBytes   int          `json:"prompt,omitempty"`
	ProjectSkills int          `json:"project_skills,omitempty"`
	GlobalSkills  int          `json:"global_skills,omitempty"`
	Snippets      int          `json:"snippets,omitempty"`
	ToolBytes     int          `json:"tools,omitempty"`
	LocalConfig   *LocalConfig `json:"local_config,omitempty"`
	CommandLine   []string     `json:"command_line,omitempty"`
}

func NewEvent(elapsedTime time.Duration, info Info) agent.Event {
	facts, err := json.Marshal(info)
	if err != nil {
		return agent.Event{Kind: agent.StartupEvent, Took: elapsedTime}
	}

	return agent.Event{Kind: agent.StartupEvent, Took: elapsedTime, State: facts}
}

const (
	sizedEmojiCells         = 4
	bannerLeftPadding       = 1
	bannerGap               = 2
	textSizingPrefix        = "\x1b]66;"
	textSizingMetadata      = "s=2:w=2"
	startupDetailsSeparator = "⧸"
	longDateLayout          = "Monday, 2 January 2006"
	commandLineSource       = "--set"
)

func RenderEvent(event agent.Event, columns int, isTextSizingSupported bool) string {
	var info Info
	if len(event.State) > 0 {
		if err := json.Unmarshal(event.State, &info); err != nil {
			return ""
		}
	}

	return RenderBanner(event.Took, false, info, columns, isTextSizingSupported)
}

func IsBannerSized(event agent.Event, columns int, isTextSizingSupported bool) bool {
	return strings.Contains(RenderEvent(event, columns, isTextSizingSupported), textSizingPrefix)
}

func RenderBanner(elapsedTime time.Duration, wasResumed bool, info Info, columns int, isTextSizingSupported bool) string {
	if wasResumed {
		return ""
	}

	emoji := session.Emoji(info.Session)
	heading := renderHeading(elapsedTime, info, false)
	bannerRoom := columns - bannerLeftPadding - sizedEmojiCells - bannerGap
	if emoji == "" || !isTextSizingSupported || style.Width(heading) > bannerRoom {
		return renderSentence(elapsedTime, info)
	}

	leftPadding := strings.Repeat(" ", bannerLeftPadding)
	indent := "\x1b[" + strconv.Itoa(bannerLeftPadding+sizedEmojiCells) + "C" + strings.Repeat(" ", bannerGap)
	details := width.Wrap(renderDetails(info, "", ""), bannerRoom)

	return leftPadding + sizedEmoji(emoji) + style.Subtle(strings.Repeat(" ", bannerGap)) + heading +
		"\n" + indent + strings.Join(details, "\n"+indent)
}

func renderSentence(elapsedTime time.Duration, info Info) string {
	return renderHeading(elapsedTime, info, true) + renderDetails(info, " with ", ".")
}

func renderHeading(elapsedTime time.Duration, info Info, shouldIncludeEmoji bool) string {
	var line strings.Builder

	_, _ = line.WriteString(style.Subtle("Agent"))
	if info.Session != "" {
		_, _ = line.WriteString(style.Subtle(" ") + style.Normal(info.Session))
		if emoji := session.Emoji(info.Session); shouldIncludeEmoji && emoji != "" {
			_, _ = line.WriteString(style.Subtle(" ") + style.Normal(emoji))
		}
	}
	_, _ = line.WriteString(style.Subtle(" ready in ") + startupDuration(elapsedTime))
	if !info.ReadyAt.IsZero() {
		_, _ = line.WriteString(style.Subtle(" on ") + style.Normal(info.ReadyAt.Format(longDateLayout)))
	}
	return line.String()
}

func renderDetails(info Info, introduction string, conclusion string) string {
	var line strings.Builder

	if introduction != "" {
		_, _ = line.WriteString(style.Subtle(introduction))
	}
	skillCount := info.ProjectSkills + info.GlobalSkills
	_, _ = line.WriteString(style.Normal(strconv.Itoa(skillCount)))
	_, _ = line.WriteString(style.Subtle(" "+util.PluralNoun(skillCount, "skill")+" ") + style.Accent(startupDetailsSeparator) + style.Subtle(" "))
	_, _ = line.WriteString(style.Normal(strconv.Itoa(info.Snippets)))
	_, _ = line.WriteString(style.Subtle(" "+util.PluralNoun(info.Snippets, "snippet")+" ") + style.Accent(startupDetailsSeparator) + style.Subtle(" "))
	_, _ = line.WriteString(startupContextTokens(info))
	sources := configSources(info)
	if len(sources) == 0 {
		_, _ = line.WriteString(style.Subtle(" context" + conclusion))
		return line.String()
	}

	lead := " context "
	for _, source := range sources {
		_, _ = line.WriteString(style.Subtle(lead) + style.Accent(startupDetailsSeparator) + style.Subtle(" "))
		_, _ = line.WriteString(style.Change(source.Name) + style.Subtle(": "))
		if len(source.Settings) == 0 {
			_, _ = line.WriteString(style.Subtle("(empty)"))
		} else {
			_, _ = line.WriteString(style.Normal(strings.Join(source.Settings, ", ")))
		}
		lead = " "
	}
	_, _ = line.WriteString(style.Subtle(conclusion))
	return line.String()
}

func configSources(info Info) []LocalConfig {
	var sources []LocalConfig
	if info.LocalConfig != nil && info.LocalConfig.Name != "" {
		sources = append(sources, *info.LocalConfig)
	}
	if len(info.CommandLine) > 0 {
		sources = append(sources, LocalConfig{Name: commandLineSource, Settings: info.CommandLine})
	}
	return sources
}

func sizedEmoji(emoji string) string {
	return textSizingPrefix + textSizingMetadata + ";" + emoji + "\x1b\\"
}

func startupDuration(elapsedTime time.Duration) string {
	var field startupLine
	field.quantity(timeTaken(elapsedTime), false)
	return field.String()
}

func startupContextTokens(info Info) string {
	bytes := info.PromptBytes + info.ToolBytes

	var field startupLine
	field.quantity(util.FormatEstimatedTokens(util.EstimateTokenCount(bytes)), false)
	return field.String()
}

type startupLine struct {
	strings.Builder
}

func (self *startupLine) dim(text string) {
	_, _ = self.WriteString(style.Subtle(text))
}

func (self *startupLine) normal(text string) {
	_, _ = self.WriteString(style.Normal(text))
}

func (self *startupLine) quantity(text string, isUnitNormal bool) {
	numberStart := 0
	if strings.HasPrefix(text, "~") {
		self.dim("~")
		numberStart++
	}

	at := numberStart
	for at < len(text) && ((text[at] >= '0' && text[at] <= '9') || text[at] == '.') {
		at++
	}

	if at == numberStart {
		self.dim(text[numberStart:])
		return
	}
	if isUnitNormal {
		self.normal(text[numberStart:])
		return
	}

	self.normal(text[numberStart:at])
	self.dim(text[at:])
}

func timeTaken(elapsedTime time.Duration) string {
	if elapsedTime < time.Millisecond {
		return elapsedTime.Round(time.Microsecond).String()
	}

	return elapsedTime.Round(time.Millisecond).String()
}
