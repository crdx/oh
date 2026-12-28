package umwelt

import (
	"bytes"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/hostcommand"
	"crdx.org/oh/internal/app/subagentrecord"
	"crdx.org/oh/pkg/agent"
)

func TestEveryEventIsGivenTheTimeItWasRecorded(t *testing.T) {
	for name, record := range map[string]func(*App) error{
		"an event of a turn": func(self *App) error {
			self.recordEvent(agent.Event{Kind: agent.UserMessageEvent, Text: "hello"})
			return nil
		},
		"a notice": func(self *App) error {
			self.recordNotice(hostcommand.BuildRanEvent(hostcommand.Result{Command: "touch notes.txt"}))
			return nil
		},
		"a notice that was pending": func(self *App) error {
			self.pendingNotices.add(caps.BuildTaskStopEvent("docs", caps.Write))
			self.settlePendingInput()
			return nil
		},
		"a fact that is not drawn": func(self *App) error {
			return self.recordUndrawnFact(agent.Event{Kind: agent.StateChangeEvent, Name: "notes"})
		},
		"a fact of a subagent": func(self *App) error {
			self.recordChildFact(subagentrecord.BuildStartedEvent("tame-adder", "child-1", "Read the notes", subagentrecord.Origin{}))
			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				self := testConversation(t, &bytes.Buffer{})
				self.currentTurn = Turn{painter: self.newPainter(true)}
				time.Sleep(time.Minute)

				if err := record(self); err != nil {
					t.Fatal(err)
				}

				if len(self.recordedEvents) != 1 || !self.recordedEvents[0].RecordedAt.Equal(time.Now()) {
					t.Errorf("recorded %+v, want one event at %s", self.recordedEvents, time.Now())
				}
			})
		})
	}
}
