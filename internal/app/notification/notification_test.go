package notification_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/internal/app/approval"
	"crdx.org/oh/internal/app/notification"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/pkg/tool/protocol"
)

func neverFocused() bool { return false }

func fakeNotifySend(t *testing.T) string {
	t.Helper()

	bin := t.TempDir()
	capturePath := filepath.Join(t.TempDir(), "arguments")
	fixture := "#!/bin/bash\nset -euo pipefail\nprintf '%s\\n' \"$@\" > \"$NOTIFY_CAPTURE\"\n"
	//nolint:gosec // an executable test fixture
	if err := os.WriteFile(filepath.Join(bin, "notify-send"), []byte(fixture), 0o700); err != nil {
		t.Fatalf("could not write fake notify-send: %v", err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("KITTY_WINDOW_ID", "")
	t.Setenv("NOTIFY_CAPTURE", capturePath)

	return capturePath
}

func capturedArguments(t *testing.T, capturePath string) []string {
	t.Helper()

	//nolint:gosec // the path is a test fixture below t.TempDir
	captured, err := os.ReadFile(capturePath)
	if err != nil {
		t.Fatalf("could not read captured arguments: %v", err)
	}

	return strings.Split(strings.TrimSuffix(string(captured), "\n"), "\n")
}

func TestPendingWakeNotificationExplainsHowToResume(t *testing.T) {
	for _, isFocused := range []bool{false, true} {
		t.Run(strconv.FormatBool(isFocused), func(t *testing.T) {
			capturePath := fakeNotifySend(t)
			if err := notification.SendPendingWake(t.Context(), nil, func() bool { return isFocused }, work.At("/workspace/project")); err != nil {
				t.Fatal(err)
			}
			if isFocused {
				if _, err := os.Stat(capturePath); !os.IsNotExist(err) {
					t.Fatalf("a focused terminal sent a notification: %v", err)
				}
				return
			}
			want := []string{
				"--icon=dialog-information",
				"--app-name=oh",
				"--",
				"oh — project",
				"Background results are waiting. The turn remains cancelled. Send a message or double-enter to resume.",
			}
			if got := capturedArguments(t, capturePath); !slices.Equal(got, want) {
				t.Errorf("got arguments %q, want %q", got, want)
			}
		})
	}
}

func TestTurnErrorNotificationNamesTheWorkspaceAndShowsTheFailure(t *testing.T) {
	capturePath := fakeNotifySend(t)

	if err := notification.SendTurnError(
		t.Context(),
		nil,
		neverFocused,
		work.At("/workspace/io"),
		errors.New("access denied"),
	); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got := capturedArguments(t, capturePath)
	want := []string{
		"--icon=dialog-error",
		"--app-name=oh",
		"--",
		"oh — io",
		"access denied",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got arguments %q, want %q", got, want)
	}
}

func TestAnApprovalNotificationNamesTheWorkspaceAndShowsThePrompt(t *testing.T) {
	capturePath := fakeNotifySend(t)

	prompt := approval.Prompt{
		Label:  "Allow example.com:443?",
		Detail: "curl example.com",
	}

	if _, err := notification.SendIfUnfocused(
		t.Context(),
		nil,
		neverFocused,
		notification.BuildApproval(work.At("/workspace/io"), prompt),
		notification.NeverExpires,
	); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got := capturedArguments(t, capturePath)
	want := []string{
		"--icon=dialog-question",
		"--app-name=oh",
		"--expire-time=0",
		"--print-id",
		"--",
		"oh — io",
		"Allow example.com:443?",
		"curl example.com",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got arguments %q, want %q", got, want)
	}
}

func TestAnApprovalNotificationShortensWhatItCannotShow(t *testing.T) {
	for name, test := range map[string]struct {
		detail string
		fields []protocol.Field
		want   string
	}{
		"nothing to show": {detail: "", want: "Continue?"},
		"blank detail":    {detail: "  \n ", want: "Continue?"},
		"one step":        {detail: "make test", want: "Continue?\nmake test"},
		"further steps":   {detail: "make test\nmake install", want: "Continue?\nmake test …"},
		"a field":         {fields: []protocol.Field{{Name: "tag", Value: "v1\x1b[31m"}}, want: "Continue?\ntag: v1"},
		"further fields": {
			fields: []protocol.Field{{Name: "tag", Value: "v1"}, {Name: "target", Value: "live"}},
			want:   "Continue?\ntag: v1 …",
		},
		"a detail and a field": {
			detail: "make test",
			fields: []protocol.Field{{Name: "tag", Value: "v1"}},
			want:   "Continue?\nmake test …",
		},
		"a very long step": {detail: strings.Repeat("ab", 60), want: "Continue?\n" + strings.Repeat("ab", 39) + "a…"},
	} {
		t.Run(name, func(t *testing.T) {
			capturePath := fakeNotifySend(t)

			prompt := approval.Prompt{Label: "Continue?", Detail: test.detail, Fields: test.fields}
			if _, err := notification.SendIfUnfocused(
				t.Context(),
				nil,
				neverFocused,
				notification.BuildApproval(work.At("/workspace/io"), prompt),
				notification.NeverExpires,
			); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			got := capturedArguments(t, capturePath)
			if message := strings.Join(got[6:], "\n"); message != test.want {
				t.Errorf("got message %q, want %q", message, test.want)
			}
		})
	}
}

func fakeSessionBus(t *testing.T, gdbusBody string) string {
	t.Helper()

	bin := t.TempDir()
	closedPath := filepath.Join(t.TempDir(), "closed")
	fixtures := map[string]string{
		"notify-send": "#!/bin/bash\nset -euo pipefail\nprintf 42\n",
		"gdbus":       "#!/bin/bash\nset -euo pipefail\n" + gdbusBody,
	}
	for name, fixture := range fixtures {
		//nolint:gosec // an executable test fixture
		if err := os.WriteFile(filepath.Join(bin, name), []byte(fixture), 0o700); err != nil {
			t.Fatalf("could not write fake %s: %v", name, err)
		}
	}
	t.Setenv("PATH", bin)
	t.Setenv("KITTY_WINDOW_ID", "")
	t.Setenv("CLOSED_CAPTURE", closedPath)

	return closedPath
}

const recordClosed = "printf '%s\\n' \"${!#}\" >> \"$CLOSED_CAPTURE\"\n"

func closedNotifications(t *testing.T, closedPath string) []string {
	t.Helper()

	//nolint:gosec // the path is a test fixture below t.TempDir
	closed, err := os.ReadFile(closedPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("could not read closed notifications: %v", err)
	}

	return strings.Split(strings.TrimSuffix(string(closed), "\n"), "\n")
}

func standingPrompt() approval.Prompt {
	return approval.Prompt{Label: "Continue?"}
}

func TestEveryStandingApprovalIsWithdrawnAtTheEnd(t *testing.T) {
	closedPath := fakeSessionBus(t, recordClosed)
	approvals := notification.NewApprovals(nil, neverFocused, work.At("/workspace/io"))

	approvals.Announce(standingPrompt())
	approvals.WithdrawAll(time.Minute)

	if got := closedNotifications(t, closedPath); !slices.Equal(got, []string{"42"}) {
		t.Errorf("got closed notifications %q, want the one standing", got)
	}
}

func TestEditsStayOutOfTheAnnouncement(t *testing.T) {
	capturePath := fakeNotifySend(t)
	approvals := notification.NewApprovals(nil, neverFocused, work.At("/workspace/io"))
	prompt := approval.Prompt{Label: "Continue?", Fields: []protocol.Field{{Name: "tag", Value: "v1"}}}

	approvals.Announce(prompt)
	prompt.Fields[0].Value = "v2"
	approvals.WithdrawAll(time.Minute)

	if got := capturedArguments(t, capturePath); got[len(got)-1] != "tag: v1" {
		t.Errorf("got arguments %q, want the field as it was announced", got)
	}
}

func TestASettledApprovalIsWithdrawnOnlyOnce(t *testing.T) {
	closedPath := fakeSessionBus(t, recordClosed)
	approvals := notification.NewApprovals(nil, neverFocused, work.At("/workspace/io"))

	withdraw := approvals.Announce(standingPrompt())
	withdraw()
	withdraw()
	approvals.WithdrawAll(time.Minute)

	if got := closedNotifications(t, closedPath); !slices.Equal(got, []string{"42"}) {
		t.Errorf("got closed notifications %q, want it closed once", got)
	}
}

func TestWithdrawingAtTheEndGivesUpOnASulkingDaemon(t *testing.T) {
	fakeSessionBus(t, "exec /bin/sleep 5\n")
	approvals := notification.NewApprovals(nil, neverFocused, work.At("/workspace/io"))

	approvals.Announce(standingPrompt())

	startedAt := time.Now()
	approvals.WithdrawAll(100 * time.Millisecond)
	if took := time.Since(startedAt); took > 2*time.Second {
		t.Errorf("waited %s for the daemon, want the grace alone", took)
	}
}

func TestAnApprovalAskedInFocusHasNothingToWithdraw(t *testing.T) {
	closedPath := fakeSessionBus(t, recordClosed)
	approvals := notification.NewApprovals(nil, func() bool { return true }, work.At("/workspace/io"))

	approvals.Announce(standingPrompt())
	approvals.WithdrawAll(time.Minute)

	if got := closedNotifications(t, closedPath); len(got) != 0 {
		t.Errorf("got closed notifications %q, want none", got)
	}
}
