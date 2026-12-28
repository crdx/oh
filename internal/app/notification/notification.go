package notification

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"crdx.org/oh/internal/app/approval"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/ui/fit"
	"crdx.org/oh/pkg/ui/width"
)

const detailWidth = 80

func SendTurnError(
	ctx context.Context,
	writeEscape EscapeWriter,
	isTerminalFocused func() bool,
	workspace *work.Space,
	failure error,
) error {
	_, err := SendIfUnfocused(ctx, writeEscape, isTerminalFocused, Args{
		Title:   formatTitle(workspace),
		Message: failure.Error(),
		Icon:    "error",
	}, ExpiresAsUsual)
	return err
}

func SendPendingWake(
	ctx context.Context,
	writeEscape EscapeWriter,
	isTerminalFocused func() bool,
	workspace *work.Space,
) error {
	_, err := SendIfUnfocused(ctx, writeEscape, isTerminalFocused, Args{
		Title:   formatTitle(workspace),
		Message: "Background results are waiting. The turn remains cancelled. Send a message or double-enter to resume.",
		Icon:    "info",
	}, ExpiresAsUsual)
	return err
}

func BuildApproval(workspace *work.Space, prompt approval.Prompt) Args {
	return Args{
		Title:   formatTitle(workspace),
		Message: formatApprovalMessage(prompt),
		Icon:    "question",
	}
}

type Approvals struct {
	writeEscape         EscapeWriter
	isTerminalFocused   func() bool
	workspace           *work.Space
	mutex               sync.Mutex
	standingWithdrawals map[int]func()
	nextIdentity        int
	withdrawalsInFlight sync.WaitGroup
}

func NewApprovals(
	writeEscape EscapeWriter,
	isTerminalFocused func() bool,
	workspace *work.Space,
) *Approvals {
	return &Approvals{
		writeEscape:         writeEscape,
		isTerminalFocused:   isTerminalFocused,
		workspace:           workspace,
		standingWithdrawals: map[int]func(){},
	}
}

func (self *Approvals) Announce(prompt approval.Prompt) func() {
	args := BuildApproval(self.workspace, prompt)
	sentNotification := make(chan Notification, 1)
	go func() {
		notice, _ := SendIfUnfocused(context.Background(), self.writeEscape, self.isTerminalFocused, args, NeverExpires)
		sentNotification <- notice
	}()

	self.mutex.Lock()
	defer self.mutex.Unlock()

	identity := self.nextIdentity
	self.nextIdentity++
	self.withdrawalsInFlight.Add(1)

	var once sync.Once
	withdraw := func() {
		once.Do(func() {
			self.mutex.Lock()
			delete(self.standingWithdrawals, identity)
			self.mutex.Unlock()

			go func() {
				defer self.withdrawalsInFlight.Done()
				_ = (<-sentNotification).Withdraw(context.Background(), self.writeEscape)
			}()
		})
	}
	self.standingWithdrawals[identity] = withdraw

	return withdraw
}

func (self *Approvals) WithdrawAll(within time.Duration) {
	self.mutex.Lock()
	withdrawalsLeft := slices.Collect(maps.Values(self.standingWithdrawals))
	self.mutex.Unlock()

	for _, withdraw := range withdrawalsLeft {
		withdraw()
	}

	allSettled := make(chan struct{})
	go func() {
		self.withdrawalsInFlight.Wait()
		close(allSettled)
	}()

	select {
	case <-allSettled:
	case <-time.After(within):
	}
}

func formatTitle(workspace *work.Space) string {
	return "oh — " + workspace.GetName()
}

func formatApprovalMessage(prompt approval.Prompt) string {
	lines := []string{prompt.Detail}
	for _, field := range prompt.Fields {
		lines = append(lines, strutil.MakeLinesPrintable(field.Name+": "+field.Value))
	}
	detail := formatDetailLine(strings.Join(lines, "\n"))
	if detail == "" {
		return prompt.Label
	}

	return prompt.Label + "\n" + detail
}

func formatDetailLine(detail string) string {
	line, rest, _ := strings.Cut(strings.TrimSpace(detail), "\n")
	if strings.TrimSpace(rest) != "" {
		line += " " + width.Ellipsis
	}

	return fit.Cut(detailWidth, line)
}
