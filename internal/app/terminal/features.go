package terminal

import (
	"io"
	"os"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/term"

	"crdx.org/oh/internal/app/background"
	"crdx.org/oh/internal/app/graphics"
	"crdx.org/oh/internal/app/textsizing"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/tty"
)

const (
	deviceQuery      = "\x1b[c"
	deviceReplyStart = "\x1b[?"

	EndOfFeatureQuery = graphics.Query + deviceQuery
)

var featureReply = regexp.MustCompile(strings.Join([]string{
	background.ReplyPattern,
	textsizing.ReplyPattern,
	graphics.ReplyPattern,
	`\x1b\[\?[0-9;]*c`,
}, "|"))

type Features struct {
	Background    style.Background
	HasTextSizing bool
	HasGraphics   bool
}

func DetectFeatures(input *os.File, output *os.File) Features {
	return readFeatures(askFeatures(input, output))
}

func readFeatures(replies []string) Features {
	return Features{
		Background:    background.Read(replies),
		HasTextSizing: textsizing.IsSupported(replies),
		HasGraphics:   graphics.IsSupported(replies),
	}
}

func askFeatures(input *os.File, output *os.File) []string {
	if !tty.Is(input) || !tty.Is(output) {
		return nil
	}

	terminalState, err := term.MakeRaw(int(input.Fd()))
	if err != nil {
		return nil
	}
	defer func() { _ = term.Restore(int(input.Fd()), terminalState) }()

	if _, err := io.WriteString(output, buildFeatureQuery()); err != nil {
		return nil
	}

	return tty.ReadReplies(input, featureReply, hasDeviceReplied)
}

func buildFeatureQuery() string {
	var questions strings.Builder
	if style.IsColourEnabled() {
		questions.WriteString(background.Query)
	}
	if os.Getenv(textsizing.WindowVariable) != "" {
		questions.WriteString(textsizing.Query)
	}
	questions.WriteString(EndOfFeatureQuery)
	return questions.String()
}

func hasDeviceReplied(replies []string) bool {
	return slices.ContainsFunc(replies, func(reply string) bool { return strings.HasPrefix(reply, deviceReplyStart) })
}
