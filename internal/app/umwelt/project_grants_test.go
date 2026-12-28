package umwelt

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/proxy"
	"crdx.org/oh/internal/sim"
	"crdx.org/oh/pkg/ui/key"
)

func TestAProjectReceivesTheToolApprovedForIt(t *testing.T) {
	rig, _ := newEndpointRig(t, sim.New(&sim.Scenario{Model: "fake", Loop: true, Turns: []sim.Turn{
		{Calls: []sim.Call{{Name: "shout", Arguments: "{}"}}},
		{Say: "Probed."},
	}}))
	projectConfig := "[tool.shout]\ndescription = \"Shout.\"\ncommand = \"./shout.sh\"\n"
	if err := os.WriteFile(filepath.Join(rig.workspace, "oh.toml"), []byte(projectConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rig.workspace, "shout.sh"), []byte("#!/bin/sh\ntouch shouted\n"), 0o700); err != nil { //nolint:gosec // the test runs it
		t.Fatal(err)
	}
	startAndAsk := func(answer string) {
		session := rig.start("--yolo", "-m", "opencode-go/fake")
		session.waitFor(tr.ProjectGrantsQuestion)
		session.typeText(answer)
		session.waitFor(readyBanner)
		session.typeText("a question" + pressEnter)
		session.waitFor("Probed.")
		session.quit()
	}
	shouted := filepath.Join(rig.workspace, "shouted")

	startAndAsk(pressLeft + pressEnter)
	if _, err := os.Stat(shouted); err == nil {
		t.Fatal("the tool ran after it was denied")
	}

	run := &startupRun{rig: rig}
	requireWithheld := func(answer string) {
		t.Helper()
		if withheld := run.run(t, "-p", "--yolo", "-m", "opencode-go/fake", "a question"); !strings.Contains(withheld, `haven't approved: tool.shout.command = "./shout.sh"`) {
			t.Errorf("a tool %s was withheld without a warning:\n%s", answer, withheld)
		}
	}
	requireWithheld("denied")

	startAndAsk(pressRight + pressEnter)
	if err := os.Remove(shouted); err != nil {
		t.Errorf("the tool allowed once did not run: %v", err)
	}
	requireWithheld("allowed once")

	startAndAsk(pressEnter)
	if _, err := os.Stat(shouted); err != nil {
		t.Errorf("the approved tool did not run: %v", err)
	}
	if approved := run.run(t, "-p", "--yolo", "-m", "opencode-go/fake", "a question"); strings.Contains(approved, "haven't approved") {
		t.Errorf("an approved tool was asked about again:\n%s", approved)
	}
}

func TestATerminationAtTheProjectApprovalGivesTheTerminalBack(t *testing.T) {
	rig := newInteractiveRig(t)
	if err := os.WriteFile(filepath.Join(rig.workspace, "oh.toml"), []byte("[grant]\nhost = [\"example.com\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	session := rig.start("--yolo", "-m", "opencode-go/fake")
	before := session.modes()
	session.waitFor(tr.ProjectGrantsQuestion)
	if err := session.command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	session.waitForDrawn("\x1b]7501;state=clear\x1b\\", 1)
	session.waitForDrawn(key.Disable, 1)
	if err := <-session.exited; err == nil {
		t.Error("oh left as if it had not been terminated")
	}

	if after := session.modes(); after.Lflag != before.Lflag || after.Iflag != before.Iflag || after.Oflag != before.Oflag {
		t.Errorf("the terminal was left in another mode: got %+v, want %+v", after, before)
	}
}

func TestAnAllowedFetchStillAsksAboutALocalAddress(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	t.Cleanup(server.Close)
	rig, _ := newEndpointRig(t, sim.New(&sim.Scenario{Model: "fake", Turns: []sim.Turn{
		{Calls: []sim.Call{{Name: "fetch", Arguments: fmt.Sprintf(`{"url":"%s/","type":"text"}`, server.URL)}}},
		{Say: "Fetched."},
	}}))

	session := rig.start("--yolo", "--set", "tool.fetch.permission=allow", "-m", "opencode-go/fake", "a question")
	session.waitForDrawn(fmt.Sprintf(tr.DestinationQuestion, strings.TrimPrefix(server.URL, "http://")), 1)
	if got := requests.Load(); got != 0 {
		t.Error("the local address was accessed before the answer")
	}
	session.typeText(pressEnter)
	session.waitFor("Fetched.")
	session.quit()
	if got := requests.Load(); got != 1 {
		t.Errorf("the local address was accessed %d times, want once", got)
	}
}

func TestADestinationNeedsTheNetworkThenAGrantOrTheUser(t *testing.T) {
	withheld := errors.New("withheld")
	refusal := errors.New("the user refused this destination")
	for name, test := range map[string]struct {
		caps caps.Set
		host string
		want error
	}{
		"a granted host without the network": {host: "example.com", want: withheld},
		"a granted host":                     {caps: caps.Network, host: "example.com"},
		"another host":                       {caps: caps.Network, host: "example.org", want: refusal},
		"another host without the network":   {host: "example.org", want: withheld},
	} {
		t.Run(name, func(t *testing.T) {
			got := admitDestination(
				caps.NewMode(test.caps), proxy.Hosts{"example.com"}, test.host, "443", withheld,
				func() error { return refusal },
			)
			if !errors.Is(got, test.want) {
				t.Errorf("got %v, want %v", got, test.want)
			}
		})
	}
}
