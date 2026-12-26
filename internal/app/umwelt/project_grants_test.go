package umwelt

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/proxy"
	"crdx.org/oh/internal/sandbox"
	"crdx.org/oh/internal/sim"
	"crdx.org/oh/pkg/ui/key"
)

func TestAProjectReceivesTheGrantsApprovedForIt(t *testing.T) {
	if err := sandbox.CheckAvailable(); err != nil {
		t.Skip(err)
	}

	granted := reachableWorkspaceDir(t)
	if err := os.WriteFile(filepath.Join(granted, "note.txt"), []byte("project knowledge"), 0o600); err != nil {
		t.Fatal(err)
	}
	stateDirectory := reachableWorkspaceDir(t)
	approvals := filepath.Join(stateDirectory, "org.crdx", "oh", "data", "project-grants.json")
	command := fmt.Sprintf(
		`{"intent":"Probe","command":"cat %s/note.txt; echo made > made-here; echo {} > %s || echo approvals held"}`, granted, approvals,
	)
	rig, _ := newEndpointRig(t, sim.New(&sim.Scenario{Model: "fake", Loop: true, Turns: []sim.Turn{
		{Calls: []sim.Call{{Name: "bash", Arguments: command}}},
		{Calls: []sim.Call{{Name: "shout", Arguments: "{}"}}},
		{Say: "Probed."},
	}}))
	rig.stateDirectory = stateDirectory
	rig.environment = append(rig.environment, "XDG_STATE_HOME="+stateDirectory)
	projectConfig := fmt.Sprintf("[default]\ncaps = \"rxw\"\n[tool.shout]\ndescription = \"Shout.\"\ncommand = \"./shout.sh\"\n[grant]\nread = [%q]\n", granted)
	if err := os.WriteFile(filepath.Join(rig.workspace, "oh.toml"), []byte(projectConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rig.workspace, "shout.sh"), []byte("#!/bin/sh\ntouch shouted\n"), 0o700); err != nil { //nolint:gosec // the test runs it
		t.Fatal(err)
	}
	run := &startupRun{rig: rig}

	unapproved := run.run(t, "-p", "-m", "opencode-go/fake", "a question")
	if strings.Contains(unapproved, "project knowledge") || !strings.Contains(unapproved, "haven't approved") {
		t.Fatalf("unapproved access was not withheld with a warning:\n%s", unapproved)
	}

	for _, name := range []string{"made-here", "shouted"} {
		if _, err := os.Stat(filepath.Join(rig.workspace, name)); err == nil {
			t.Errorf("%s was made without approval", name)
		}
	}

	chosen := run.run(t, "-p", "-crx", "-m", "opencode-go/fake", "a question")
	if !strings.Contains(chosen, "haven't approved: tool shout") {
		t.Errorf("capabilities chosen on the command line were still asked about:\n%s", chosen)
	}

	session := rig.start("-m", "opencode-go/fake")
	session.waitFor("this access?")
	session.typeText(pressEnter)
	session.waitFor(readyBanner)
	session.typeText("a question" + pressEnter)
	session.waitFor("Probed.")
	session.quit()

	for _, name := range []string{"made-here", "shouted"} {
		if _, err := os.Stat(filepath.Join(rig.workspace, name)); err != nil {
			t.Errorf("what was approved did not make %s: %v", name, err)
		}
	}

	approved := run.run(t, "-p", "-m", "opencode-go/fake", "a question")
	if !strings.Contains(approved, "project knowledge") || strings.Contains(approved, "haven't approved") {
		t.Errorf("approved access was not granted:\n%s", approved)
	}
	if !strings.Contains(approved, "approvals held") {
		t.Errorf("a command could write the approvals:\n%s", approved)
	}
}

func TestATerminationAtTheProjectApprovalGivesTheTerminalBack(t *testing.T) {
	rig := newInteractiveRig(t)
	if err := os.WriteFile(filepath.Join(rig.workspace, "oh.toml"), []byte("[grant]\nhost = [\"example.com\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	session := rig.start("--yolo", "-m", "opencode-go/fake")
	before := session.modes()
	session.waitFor("Always allow")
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

func TestAGrantedHostIsAccessedWithoutAsking(t *testing.T) {
	if err := sandbox.CheckAvailable(); err != nil {
		t.Skip(err)
	}

	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	t.Cleanup(server.Close)
	_, port, _ := strings.Cut(strings.TrimPrefix(server.URL, "http://"), ":")
	destination := proxy.HostName + ":" + port

	for name, call := range map[string]sim.Call{
		"bash":  {Name: "bash", Arguments: fmt.Sprintf(`{"intent":"Probe","command":"curl -sS http://%s/","network":"proxy"}`, destination)},
		"fetch": {Name: "fetch", Arguments: fmt.Sprintf(`{"url":"http://%s/","type":"text"}`, destination)},
	} {
		t.Run(name, func(t *testing.T) {
			requests.Store(0)
			rig, _ := newEndpointRig(t, sim.New(&sim.Scenario{Model: "fake", Turns: []sim.Turn{
				{Calls: []sim.Call{call}},
				{Say: "Probed."},
			}}))
			rig.stateDirectory = reachableWorkspaceDir(t)
			rig.environment = append(rig.environment, "XDG_STATE_HOME="+rig.stateDirectory)

			session := rig.start("--set", "grant.host+="+destination, "-crxn", "-m", "opencode-go/fake", "a question")
			session.waitFor("Probed.")
			session.quit()
			if got := requests.Load(); got == 0 {
				t.Error("the granted host was not accessed")
			}
		})
	}
}

func TestAProxiedCommandAsksBeforeItAccessesAHost(t *testing.T) {
	if err := sandbox.CheckAvailable(); err != nil {
		t.Skip(err)
	}

	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	t.Cleanup(server.Close)
	_, port, _ := strings.Cut(strings.TrimPrefix(server.URL, "http://"), ":")
	destination := proxy.HostName + ":" + port
	call := sim.Call{Name: "bash", Arguments: fmt.Sprintf(`{"intent":"Probe","command":"curl -sS http://%s/","network":"proxy"}`, destination)}
	rig, endpoint := newEndpointRig(t, sim.New(&sim.Scenario{Model: "fake", Turns: []sim.Turn{
		{Calls: []sim.Call{call}},
		{Calls: []sim.Call{call}},
		{Say: "Probed."},
	}}))
	rig.stateDirectory = reachableWorkspaceDir(t)
	rig.environment = append(rig.environment, "XDG_STATE_HOME="+rig.stateDirectory)
	question := fmt.Sprintf(tr.DestinationQuestion, destination)

	session := rig.start("-crxn", "-m", "opencode-go/fake", "a question")
	session.waitForDrawn(question, 1)
	if got := requests.Load(); got != 0 {
		t.Error("the host was accessed before the answer")
	}
	questionCount := session.Count(question)
	session.typeText(pressEnter)
	session.waitForDrawn(question, questionCount+1)
	session.typeText(pressLeft)
	session.waitForShown("[" + tr.DenyOption + "]")
	session.typeText(pressEnter)
	session.waitFor("Probed.")
	session.quit()

	if got := requests.Load(); got != 1 {
		t.Errorf("the host was accessed %d times, want only the allowed one", got)
	}
	sent := endpoint.GetRequests()
	if result := sent[len(sent)-1].Input; !slices.ContainsFunc(result, func(entry sim.Entry) bool {
		return entry.Type == sim.CallOutput && strings.Contains(entry.Output, "user denied it "+destination)
	}) {
		t.Error("the model was never told that the user denied the host")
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
