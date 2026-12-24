package umwelt

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/shell"
	"crdx.org/oh/internal/sim"
)

func TestAProjectReceivesTheGrantsApprovedForIt(t *testing.T) {
	if err := shell.RequireSandbox(t.Context()); err != nil {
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
	projectConfig := fmt.Sprintf("[default]\ncaps = \"rxw\"\n[tool.shout]\ndescription = \"Shout.\"\ncommand = \"./shout.sh\"\n[grants]\nread = [%q]\n", granted)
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
