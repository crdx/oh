package preview

import (
	"strings"

	"crdx.org/oh/internal/app/dynamic"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/painter"
	"crdx.org/oh/internal/app/store"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/internal/money"
	"crdx.org/oh/pkg/agent"
)

const minimumRoom = 20

type Options struct {
	IsRunning bool
	Delta     agent.Delta
	Reasoning output.ReasoningRendering
	View      output.View
}

func Read(directory string, name string, currency money.Currency, room int) ([]string, error) {
	watch := Watch{Directory: directory, Name: name, Currency: currency}
	if err := watch.Refresh(); err != nil {
		return nil, err
	}
	return DrawSession(watch.storedSession, watch.workspace, currency, room, Options{}), nil
}

func DrawSession(storedSession *store.Session, workspace *work.Space, currency money.Currency, room int, options Options) []string {
	tariff := painter.Tariff{Prices: storedSession.Meta.Prices(), Currency: currency}
	return options.draw(storedSession.Events, tariff, workspace, room)
}

func Draw(events []agent.Event, tariff painter.Tariff, workspace *work.Space, room int) []string {
	return Options{}.draw(events, tariff, workspace, room)
}

func (self Options) draw(events []agent.Event, tariff painter.Tariff, workspace *work.Space, room int) []string {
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
		picasso.ShowViewsFrom(painter.ShowingOnly(self.View))
	}
	picasso.PriceCacheRebuildsAt(tariff)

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

	return rows(conversation.String())
}

func rows(conversation string) []string {
	conversation = strings.ReplaceAll(conversation, "\r\n", "\n")
	conversation = strings.TrimSuffix(conversation, "\n")
	if conversation == "" {
		return nil
	}

	return strings.Split(conversation, "\n")
}
