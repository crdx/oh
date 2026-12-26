package preview

import (
	"strings"

	"crdx.org/oh/internal/app/dynamic"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/painter"
	"crdx.org/oh/internal/app/store"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/pkg/agent"
)

const minimumRoom = 20

type Options struct {
	IsRunning bool
	Delta     agent.Delta
	Reasoning output.ReasoningRendering
	View      output.View
}

func Read(directory string, name string, room int) ([]string, error) {
	watch := Watch{Directory: directory, Name: name}
	if err := watch.Refresh(); err != nil {
		return nil, err
	}
	return DrawSession(watch.storedSession, watch.workspace, room, Options{}), nil
}

func DrawSession(storedSession *store.Session, workspace *work.Space, room int, options Options) []string {
	return options.draw(storedSession.Events, workspace, room)
}

func (self Options) draw(events []agent.Event, workspace *work.Space, room int) []string {
	var conversation strings.Builder

	var screen *output.Screen
	if room > 0 {
		screen = output.NewTerminalOfSize(&conversation, max(room, minimumRoom), 0).
			AppendOnly().
			WithoutMessageMarks()
	} else {
		screen = output.New(&conversation)
	}
	picasso := painter.New(screen, self.IsRunning, nil, workspace, output.StreamingModeASAP)
	picasso.RenderReasoningAs(self.Reasoning)
	if self.View != (output.View{}) {
		picasso.ShowViewsFrom(painter.ShowOnly(self.View))
	}

	for _, event := range events {
		picasso.DrawEvent(event)
	}
	if self.IsRunning {
		if self.Delta.Text != "" {
			picasso.DrawDelta(self.Delta)
		}
		picasso.Stop()
	} else {
		picasso.Close(dynamic.Cancelled)
	}
	screen.End()

	return splitRows(conversation.String())
}

func splitRows(conversation string) []string {
	conversation = strings.ReplaceAll(conversation, "\r\n", "\n")
	conversation = strings.TrimSuffix(conversation, "\n")
	if conversation == "" {
		return nil
	}

	return strings.Split(conversation, "\n")
}
