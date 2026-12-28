package umwelt

import (
	"bytes"
	"errors"
	"regexp"
	"strings"
	"testing"
	"testing/synctest"

	"crdx.org/oh/internal/app/approval"
	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/subagentrecord"
	"crdx.org/oh/internal/app/turn"
	"crdx.org/oh/pkg/tool/protocol"
)

var terminalReport = regexp.MustCompile(`\x1b\](?:9;4|7501);[^\x1b]*\x1b\\`)

func terminalReports(drawn string) string {
	return strings.Join(terminalReport.FindAllString(drawn, -1), "\n")
}

func TestGoldenTheTerminalIsToldTheStatus(t *testing.T) {
	passes := map[string]func() string{}
	for name, act := range map[string]func(*testing.T, *App){
		"an answered turn": func(_ *testing.T, self *App) {
			completeTurn(self)
		},
		"an interrupted turn": func(_ *testing.T, self *App) {
			self.start("are you there")
			self.currentTurn.Interrupt(errors.New("stopped by hand"))
			for report := range self.currentTurn.GetEvents() {
				self.onTurn(report)
			}
			self.onTurnEnd()
		},
		"a failed turn": func(_ *testing.T, self *App) {
			self.currentTurn = Turn{
				painter: self.newPainter(true),
				Stream:  testTurnStream(nil, nil, turn.State{Running: true, Err: errors.New("the provider went away")}),
			}
			self.reportStatus()
			self.onTurnEnd()
		},
		"a queued message": func(_ *testing.T, self *App) {
			self.start("are you there")
			self.queuedTurn.Replace("and are you still there")
			for range 2 {
				for report := range self.currentTurn.GetEvents() {
					self.onTurn(report)
				}
				self.onTurnEnd()
			}
		},
		"a subagent outliving the turn": func(_ *testing.T, self *App) {
			self.start("watch the build")
			self.onSubagentEvent(subagentrecord.BuildStartedEvent("tame-adder", "adder", "Watch the build", subagentrecord.Origin{}))
			for report := range self.currentTurn.GetEvents() {
				self.onTurn(report)
			}
			self.onTurnEnd()
			self.onSubagentEvent(subagentrecord.BuildFinishedEvent("tame-adder", subagentrecord.Stopped, "", nil, subagentrecord.Outcome{}))
		},
		"a lookup approval":      approveDuringATurn(approval.ForLookup("the subject", "")),
		"a custom tool approval": approveDuringATurn(approval.ForTool("commit", "", protocol.Approval{})),
		"a custom tool approval with a long question": approveDuringATurn(approval.ForTool("commit", "", protocol.Approval{
			Question: strings.Repeat("Commit these files? ", 200),
		})),
		"an approval nobody answers": func(t *testing.T, self *App) {
			t.Helper()

			self.currentTurn = Turn{Stream: testRunningTurnStream(), painter: self.newPainter(true)}
			self.reportStatus()
			result := standApproval(t, self, approval.ForLookup("the subject", ""))
			if err := <-result; err == nil {
				t.Fatal("an unanswered approval was granted")
			}
			<-self.approvals.GetChanges()
			self.onApprovalChange()
		},
		"quitting": func(_ *testing.T, self *App) {
			self.currentTurn = Turn{Stream: testRunningTurnStream(), painter: self.newPainter(true)}
			self.reportStatus()
			self.screen.Release(true)
		},
	} {
		passes[name] = func() string {
			var drawn string
			synctest.Test(t, func(t *testing.T) {
				self := testConversation(t, &bytes.Buffer{})
				var screenOutput strings.Builder
				self.screen = output.NewTerminalOfSize(&screenOutput, replayColumns, replayLines)
				self.mode = caps.NewMode(caps.Read)
				self.reportStatus()
				act(t, self)
				drawn = terminalReports(screenOutput.String())
			})
			return drawn
		}
	}
	compareWithGolden(t, "terminal-status", ".ansi", passes)
}

func approveDuringATurn(prompt approval.Prompt) func(*testing.T, *App) {
	return func(t *testing.T, self *App) {
		t.Helper()

		self.currentTurn = Turn{Stream: testRunningTurnStream(), painter: self.newPainter(true)}
		self.reportStatus()
		result := standApproval(t, self, prompt)
		allowApprovalOnce(self)
		if err := <-result; err != nil {
			t.Fatal(err)
		}
		self.onTurnEnd()
	}
}
