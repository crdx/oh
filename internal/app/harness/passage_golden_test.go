package harness

import (
	"bytes"
	"testing"
	"time"

	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/pkg/agent"
)

func TestGoldenALiveSessionToldOfThePassageOfTimeBetweenTurns(t *testing.T) {
	passes := map[string]func() string{
		"a gap within the threshold": func() string { return livePassageGoldenStream(t, time.Hour-time.Second) },
		"a gap past the threshold":   func() string { return livePassageGoldenStream(t, 3*time.Hour) },
	}
	compareWithGolden(t, "live-passage", ".ansi", passes)
	compareWithGolden(t, "live-passage", ".screen", shownPasses(t, passes))
}

func livePassageGoldenStream(t *testing.T, gap time.Duration) string {
	t.Helper()

	var screenOutput bytes.Buffer
	self := testConversation(t, &screenOutput)
	self.screen = output.NewTerminalOfSize(&screenOutput, replayColumns, replayLines)
	self.agent = agent.New("", &notingProvider{}, nil)
	self.resyncThreshold = builtInConfig(t).Agent.Resync.Duration
	now := time.Now()
	self.now = func() time.Time { return now }

	completeTurn(self)
	now = now.Add(gap)
	completeTurn(self)

	return screenOutput.String()
}
