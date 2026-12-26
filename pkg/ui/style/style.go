package style

import (
	"fmt"
	"image/color"
	"os"
	"strconv"
	"strings"

	"crdx.org/col"

	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/ui/escape"
	"crdx.org/oh/pkg/ui/tty"
	"crdx.org/oh/pkg/ui/width"
)

type Style func(format any, args ...any) string

const reset = "\x1b[0m"

var (
	Accent Style = buildAccentStyle()
	Normal Style = buildTextStyle()
	Dim    Style = buildDimStyle()

	Answer     Style = Normal
	Call       Style = Normal
	TypedInput Style = Normal

	PreviewLoadHint       Style = decorate(col.Italic, decorate(col.Dim, Success))
	PreviewRunningHint    Style = decorate(col.Italic, decorate(col.Dim, Change))
	Reasoning             Style = decorate(col.Italic, Dim)
	RunningSession        Style = decorate(col.Italic, Dim)
	OtherWorkspaceSession Style = Dim
	Column                Style = decorate(col.Underline, Dim)
	Greeting              Style = col.Italic
	PendingPrefix         Style = col.Underline

	Success Style = buildSuccessStyle()
	Read    Style = buildSuccessStyle()

	Change      Style = buildWarningStyle()
	Warning     Style = buildWarningStyle()
	Write       Style = buildWarningStyle()
	StoppedTurn Style = buildWarningStyle()

	Info          Style = buildInformationStyle()
	Shell         Style = buildInformationStyle()
	Network       Style = buildInformationStyle()
	Subagents     Style = buildInformationStyle()
	QuietSubagent Style = col.Dim
	Lookup        Style = buildInformationStyle()
	Git           Style = buildInformationStyle()
	ScratchAlias  Style = decorate(col.Italic, Info)

	Failure Style = buildDangerStyle()
	Hazard  Style = buildDangerStyle()

	LowPrice    Style = buildSuccessStyle()
	HighPrice   Style = buildWarningStyle()
	MediumPrice Style = buildInformationStyle()
	WtfPrice    Style = buildDangerStyle()

	CancelledCall Style = Dim
	Qualifier     Style = Dim
	Result        Style = Dim
	Rule          Style = Dim
	Subtle        Style = Dim
	ScrolledInput Style = Dim

	Note Style = buildNoteBackgroundStyle()
	User Style = buildUserBackgroundStyle()

	Skill Style = buildSkillStyle()

	Subject Style = buildAccentStyle()
	Spinner Style = buildAccentStyle()
	Prompt  Style = buildAccentStyle()

	ChosenRow Style = buildAccentStyle()
	Caret     Style = col.Reverse

	Simulation Style = buildSimulationGradientStyle()

	Heading         Style = buildHeadingStyle()
	MarkdownHeading Style = decorate(col.Bold, Heading)

	Link    Style = buildLinkStyle()
	Address Style = Dim
	Code    Style = buildInlineCodeStyle()
	Block   Style = Dim
	Quote   Style = Dim
	Bullet  Style = buildAccentStyle()
	Border  Style = Dim

	Comment     Style = buildCodeCommentStyle()
	Keyword     Style = buildCodeKeywordStyle()
	Function    Style = buildCodeFunctionStyle()
	Literal     Style = buildCodeLiteralStyle()
	Number      Style = buildCodeNumberStyle()
	Type        Style = buildCodeTypeStyle()
	Operator    Style = buildCodeOperatorStyle()
	Variable    Style = buildTextStyle()
	Punctuation Style = buildTextStyle()

	InsertedText Style = buildDiffAddedStyle()
	DeletedText  Style = buildDiffRemovedStyle()
	Hunk         Style = buildInformationStyle()

	CleanTree    Style = buildSuccessStyle()
	DirtyTree    Style = buildWarningStyle()
	TroubledTree Style = buildDangerStyle()
	Divergence   Style = buildInformationStyle()
)

func ExecWhenWritable(isWritable bool) Style {
	if isWritable {
		return Write
	}

	return Read
}

var isColorEnabled = true

func IsColourEnabled() bool {
	return isColorEnabled
}

func Init(screen any) func() {
	previous := isColorEnabled

	apply(os.Getenv("NO_COLOR") == "" && tty.Is(screen))

	return func() {
		apply(previous)
	}
}

func ForceColour() func() {
	previous := isColorEnabled

	apply(true)

	return func() {
		apply(previous)
	}
}

func apply(isEnabled bool) {
	isColorEnabled = isEnabled

	if isEnabled {
		col.Enable()
	} else {
		col.Disable()
	}
}

func (self Style) Over(text string) string {
	openingSequence, closingSequence, found := self.splitSequences()
	if !found || openingSequence == "" {
		return text
	}

	resumedText := strings.TrimSuffix(strings.ReplaceAll(text, reset, reset+openingSequence), openingSequence)
	if strings.HasSuffix(resumedText, closingSequence) {
		return openingSequence + resumedText
	}

	return openingSequence + resumedText + closingSequence
}

func (self Style) ForceOver(text string) string {
	openingSequence, closingSequence, found := self.splitSequences()
	if !found || openingSequence == "" {
		return text
	}

	var output strings.Builder
	output.WriteString(openingSequence)
	for at := 0; at < len(text); {
		offset := strings.IndexByte(text[at:], '\x1b')
		if offset < 0 {
			output.WriteString(text[at:])
			break
		}

		start := at + offset
		output.WriteString(text[at:start])
		sequence := escape.GetSequence(text, start)
		output.WriteString(text[start:sequence.End])
		if sequence.IsStyle && text[sequence.End-1] == 'm' {
			output.WriteString(openingSequence)
		}
		at = sequence.End
	}
	output.WriteString(closingSequence)

	return output.String()
}

func (self Style) RenderLines(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = self(line)
	}

	return strings.Join(lines, "\n")
}

func (self Style) Join(parts ...string) string {
	joinedText := strutil.JoinNonEmpty(parts...)
	if joinedText == "" {
		return ""
	}

	return self(joinedText)
}

func (self Style) splitSequences() (string, string, bool) {
	const marker = "\x00"

	return strings.Cut(self(marker), marker)
}

func MeasureWidth(text string) int {
	return width.Of(text)
}

func FormatError(err error) string {
	lines := strings.Split(err.Error(), "\n")
	for i, line := range lines {
		lines[i] = strutil.CapitaliseSentence(line)
		if i > 0 {
			lines[i] = "  " + lines[i]
		}
	}

	return Failure("✗ " + strings.Join(lines, "\n"))
}

func Strip(text string) string {
	var out strings.Builder

	for at := 0; at < len(text); {
		if text[at] == '\x1b' {
			sequence := escape.GetSequence(text, at)
			out.WriteString(sequence.Text)
			at = sequence.End
			continue
		}

		end := at + 1
		for end < len(text) && text[end] != '\x1b' {
			end++
		}
		out.WriteString(text[at:end])
		at = end
	}

	return out.String()
}

func FormatQuantity(text string) string {
	var out strings.Builder

	for start := 0; start < len(text); {
		end := start + 1
		for end < len(text) && isNumeric(text[end]) == isNumeric(text[start]) {
			end++
		}

		run := text[start:end]
		if isNumeric(text[start]) {
			out.WriteString(Normal(run))
		} else {
			out.WriteString(Subtle(run))
		}

		start = end
	}

	return out.String()
}

func isNumeric(character byte) bool {
	return character >= '0' && character <= '9' || character == '.' || character == '?'
}

func decorate(decoration Style, inner Style) Style {
	return func(format any, args ...any) string {
		return decoration(inner(format, args...))
	}
}

func buildSimulationGradientStyle() Style {
	return func(format any, args ...any) string {
		text := fmt.Sprint(format)

		if len(args) > 0 {
			text = fmt.Sprintf(text, args...)
		}

		if !isColorEnabled {
			return text
		}

		gradient := activeTheme.Load().simulation

		var paint strings.Builder

		runes := []rune(text)
		for i, character := range runes {
			paint.WriteString("\x1b[")
			paint.WriteString(italicCode)
			paint.WriteString(";")
			paint.WriteString(formatColourSequence(blend(gradient.from, gradient.to, i, len(runes))))
			paint.WriteString("m")
			paint.WriteRune(character)
			paint.WriteString(reset)
		}

		return paint.String()
	}
}

func blend(from color.RGBA, to color.RGBA, step int, steps int) color.RGBA {
	if steps <= 1 {
		return from
	}

	along := float64(step) / float64(steps-1)

	return color.RGBA{
		R: blendChannel(from.R, to.R, along),
		G: blendChannel(from.G, to.G, along),
		B: blendChannel(from.B, to.B, along),
		A: 0xff,
	}
}

func blendChannel(from uint8, to uint8, along float64) uint8 {
	return uint8(float64(from) + (float64(to)-float64(from))*along)
}

func buildTextStyle() Style {
	return buildThemedForeground(func(theme *compiledTheme) string { return theme.text })
}

func buildDimStyle() Style {
	return buildThemedForeground(func(theme *compiledTheme) string { return theme.dim })
}

func buildAccentStyle() Style {
	return buildThemedForeground(func(theme *compiledTheme) string { return theme.accent })
}

func buildSuccessStyle() Style {
	return buildThemedForeground(func(theme *compiledTheme) string { return theme.success })
}

func buildInformationStyle() Style {
	return buildThemedForeground(func(theme *compiledTheme) string { return theme.info })
}

func buildWarningStyle() Style {
	return buildThemedForeground(func(theme *compiledTheme) string { return theme.warning })
}

func buildDangerStyle() Style {
	return buildThemedForeground(func(theme *compiledTheme) string { return theme.danger })
}

func buildHeadingStyle() Style {
	return buildThemedForeground(func(theme *compiledTheme) string { return theme.heading })
}

func buildLinkStyle() Style {
	return buildThemedForeground(func(theme *compiledTheme) string { return theme.link })
}

func buildInlineCodeStyle() Style {
	return buildThemedForeground(func(theme *compiledTheme) string { return theme.inlineCode })
}

func buildCodeTypeStyle() Style {
	return buildThemedForeground(func(theme *compiledTheme) string { return theme.codeType })
}

func buildCodeLiteralStyle() Style {
	return buildThemedForeground(func(theme *compiledTheme) string { return theme.codeLiteral })
}

func buildCodeOperatorStyle() Style {
	return buildThemedForeground(func(theme *compiledTheme) string { return theme.codeOperator })
}

func buildCodeKeywordStyle() Style {
	return buildThemedForeground(func(theme *compiledTheme) string { return theme.codeKeyword })
}

func buildCodeFunctionStyle() Style {
	return buildThemedForeground(func(theme *compiledTheme) string { return theme.codeFunction })
}

func buildCodeNumberStyle() Style {
	return buildThemedForeground(func(theme *compiledTheme) string { return theme.codeNumber })
}

func buildCodeCommentStyle() Style {
	return buildThemedForeground(func(theme *compiledTheme) string { return theme.codeComment })
}

func buildDiffAddedStyle() Style {
	return buildThemedForeground(func(theme *compiledTheme) string { return theme.diffAdded })
}

func buildDiffRemovedStyle() Style {
	return buildThemedForeground(func(theme *compiledTheme) string { return theme.diffRemoved })
}

func buildSkillStyle() Style {
	return buildThemedForeground(func(theme *compiledTheme) string { return theme.skill })
}

func buildUserBackgroundStyle() Style {
	return buildThemedBackground(func(theme *compiledTheme) string { return theme.userBackground })
}

func buildNoteBackgroundStyle() Style {
	return buildThemedBackground(func(theme *compiledTheme) string { return theme.noteBackground })
}

func buildThemedForeground(selectCode func(*compiledTheme) string) Style {
	return func(format any, args ...any) string {
		text := fmt.Sprint(format)

		if len(args) > 0 {
			text = fmt.Sprintf(text, args...)
		}

		code := selectCode(activeTheme.Load())
		if code == "" || !isColorEnabled {
			return text
		}

		return "\x1b[" + code + "m" + text + reset
	}
}

func buildThemedBackground(selectCode func(*compiledTheme) string) Style {
	return func(format any, args ...any) string {
		text := fmt.Sprint(format)

		if len(args) > 0 {
			text = fmt.Sprintf(text, args...)
		}

		code := selectCode(activeTheme.Load())
		if code == "" || !isColorEnabled {
			return text
		}

		openingSequence := "\x1b[" + code + "m"
		text = strings.ReplaceAll(text, reset, reset+openingSequence)

		return openingSequence + text + reset
	}
}

func formatColourSequence(value color.RGBA) string {
	return foregroundLayer + ";2;" + formatChannels(value)
}

func formatChannels(value color.RGBA) string {
	return fmt.Sprintf("%d;%d;%d", value.R, value.G, value.B)
}

func parseColour(value string) (color.RGBA, bool) {
	if len(value) != len("#rrggbb") || value[0] != '#' {
		return color.RGBA{}, false
	}

	colourValue := color.RGBA{A: 0xff}

	for i, channel := range []*uint8{&colourValue.R, &colourValue.G, &colourValue.B} {
		at := 1 + i*2

		channelValue, err := strconv.ParseUint(value[at:at+2], 16, 8)
		if err != nil {
			return color.RGBA{}, false
		}

		*channel = uint8(channelValue)
	}

	return colourValue, true
}
