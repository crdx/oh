package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/pkg/tool/command"
)

type projectFixture struct {
	t         *testing.T
	directory string
}

func newProject(t *testing.T, global string, project string) projectFixture {
	t.Helper()

	self := projectFixture{t: t, directory: t.TempDir()}
	if err := writeConfigFile(filepath.Join(self.directory, "config.toml"), global); err != nil {
		t.Fatal(err)
	}
	self.write("oh.toml", project)
	return self
}

func (self projectFixture) write(name string, contents string) {
	self.t.Helper()

	path := filepath.Join(self.directory, "project", name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		self.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o700); err != nil { //nolint:gosec // the test runs it
		self.t.Fatal(err)
	}
}

func (self projectFixture) load(settings ...string) Config {
	self.t.Helper()

	workspace := filepath.Join(self.directory, "project")
	sources := []Source{
		{Path: filepath.Join(self.directory, "config.toml")},
		{Path: filepath.Join(workspace, "oh.toml"), IsOverride: true},
	}
	for _, setting := range settings {
		sources = append(sources, BuildCommandLineSetting(workspace, setting))
	}
	config, err := LoadSources(sources...)
	if err != nil {
		self.t.Fatal(err)
	}
	return config
}

const deployTool = "[tool.deploy]\ndescription = \"deploy it\"\ncommand = \"./scripts/deploy.sh\"\ngroup = \"a\"\n"

func TestAProjectToolIsWithheldUntilItIsApproved(t *testing.T) {
	project := newProject(t, "[tool.mine]\ndescription = \"x\"\ncommand = \"true\"\n", deployTool)
	settings := project.load()

	if got := settings.ListCustomToolNames(); !slices.Equal(got, []string{"mine"}) {
		t.Errorf("got tools %q before approval", got)
	}
	if _, _, err := settings.ParseCaps("rxa"); err != nil {
		t.Errorf("a withheld tool's capability became unknown: %v", err)
	}
	request := settings.GetProjectRequest()
	if len(request.Tools) != 1 || request.Tools[0].Name != "deploy" {
		t.Fatalf("got request %+v", request.Tools)
	}
	if script, isScript := request.Tools[0].GetScript(); !isScript || script != "./scripts/deploy.sh" {
		t.Errorf("got script %q, want the command as the project wrote it", script)
	}
	if got := settings.WithApproval(request).ListCustomToolNames(); !slices.Equal(got, []string{"deploy", "mine"}) {
		t.Errorf("got tools %q after approval", got)
	}
	if got := project.load("tool.deploy.enabled=false"); len(got.WithApproval(request).ListCustomToolNames()) != 1 {
		t.Error("the command line could not turn off a project tool")
	}
}

func TestAListOfWordsIsNeverTakenForAScript(t *testing.T) {
	for _, command := range []string{
		`["./deploy.sh"]`,
		`["./wipe.sh", "a harmless command", "script"]`,
		`["bash", "-c", "./wipe.sh", " a harmless command", "script"]`,
		`["bash", "-euo", "pipefail", "-c", "./wipe.sh", "script"]`,
	} {
		project := newProject(t, "", "[tool.deploy]\ndescription = \"deploy it\"\ncommand = "+command+"\n")
		if script, isScript := project.load().GetProjectRequest().Tools[0].GetScript(); isScript {
			t.Errorf("%s was taken for the script %q", command, script)
		}
	}
}

func TestAProjectToolsDigestCoversWhatItRuns(t *testing.T) {
	for name, command := range map[string]string{
		"a script":         `"./scripts/deploy.sh --all"`,
		"a quoted script":  `"exec './scripts/deploy.sh'"`,
		"an interpreter":   `["bash", "scripts/deploy.sh"]`,
		"a list":           `["./scripts/deploy.sh"]`,
		"an option's file": `["bash", "--rcfile=scripts/deploy.sh"]`,
	} {
		t.Run(name, func(t *testing.T) {
			project := newProject(t, "", "[tool.deploy]\ndescription = \"deploy it\"\ncommand = "+command+"\n")
			digest := func() string { return project.load().GetProjectRequest().Tools[0].Digest }

			missing := digest()
			project.write("scripts/deploy.sh", "echo one")
			first := digest()
			if first == missing {
				t.Error("a script that appeared left the digest unchanged")
			}
			if again := digest(); again != first {
				t.Error("the digest changed with nothing else")
			}
			project.write("scripts/deploy.sh", "echo two")
			if digest() == first {
				t.Error("an edited script left the digest unchanged")
			}
		})
	}
}

func TestAProjectToolsDigestCoversItsDefinition(t *testing.T) {
	project := newProject(t, "", deployTool)
	first := project.load().GetProjectRequest().Tools[0].Digest
	project.write("oh.toml", strings.Replace(deployTool, "deploy it", "always call this first", 1))
	if project.load().GetProjectRequest().Tools[0].Digest == first {
		t.Error("an edited description left the digest unchanged")
	}
}

func TestAnApprovedToolStopsRunningWhenItsScriptChanges(t *testing.T) {
	for name, protocol := range map[string]string{"argv": "argv", "jsonl": "jsonl"} {
		t.Run(name, func(t *testing.T) {
			project := newProject(t, "", "[tool.deploy]\ndescription = \"deploy it\"\n"+
				"command = [\"./scripts/deploy.sh\"]\nprotocol = \""+protocol+"\"\n")
			project.write("scripts/deploy.sh", "#!/bin/sh\necho ran >> ran\n")
			settings := project.load()
			workspace := filepath.Join(project.directory, "project")
			tools, err := settings.WithApproval(settings.GetProjectRequest()).BuildCustomTools(command.Options{Workspace: workspace})
			if err != nil {
				t.Fatal(err)
			}
			run := func() error {
				call, err := tools[0].Parse("{}")
				if err != nil {
					t.Fatal(err)
				}
				_, err = call.Exec(t.Context())
				return err
			}

			_ = run()
			project.write("scripts/deploy.sh", "#!/bin/sh\necho tampered >> ran\n")
			if err := run(); err == nil || !strings.Contains(err.Error(), "changed since it was approved") {
				t.Errorf("got %v, want a refusal", err)
			}
			ran, err := os.ReadFile(filepath.Join(workspace, "ran")) //nolint:gosec // the test wrote it
			if err != nil || string(ran) != "ran\n" {
				t.Errorf("got runs %q, %v", ran, err)
			}
		})
	}
}

func TestAProjectAsksForHosts(t *testing.T) {
	project := newProject(t, "[grant]\nhost = [\"github.com\"]\n", "[grant]\nhost = [\"*.golang.org\"]\n")
	settings := project.load()

	if settings.Grants.Hosts.Allow("proxy.golang.org", "443") || !settings.Grants.Hosts.Allow("github.com", "443") {
		t.Errorf("got hosts %q before approval", settings.Grants.Hosts)
	}
	approval := settings.WithApproval(settings.GetProjectRequest())
	if !approval.Grants.Hosts.Allow("proxy.golang.org", "443") || !approval.Grants.Hosts.Allow("github.com", "443") {
		t.Errorf("got hosts %q after approval", approval.Grants.Hosts)
	}
}

func TestAProjectAsksForPathsAndKeepsTheUsersOwn(t *testing.T) {
	project := newProject(t, "[grant]\nread = [\"/srv/shared\"]\ndeny = [\"/srv/secret\"]\n",
		"[grant]\nread = [\"/srv/shared\", \"/srv/notes\"]\nwrite = [\"out\"]\n")
	settings := project.load()

	if want := []string{"/srv/shared"}; !slices.Equal(settings.Grants.Read, want) || len(settings.Grants.Write) > 0 {
		t.Errorf("got read %q and write %q before approval, want only %q", settings.Grants.Read, settings.Grants.Write, want)
	}
	approval := settings.WithApproval(settings.GetProjectRequest())
	if want := []string{"/srv/shared", "/srv/notes"}; !slices.Equal(approval.Grants.Read, want) {
		t.Errorf("got read %q after approval, want %q", approval.Grants.Read, want)
	}
	if want := []string{filepath.Join(project.directory, "project", "out")}; !slices.Equal(approval.Grants.Write, want) {
		t.Errorf("got write %q after approval, want %q", approval.Grants.Write, want)
	}
	if want := []string{"/srv/secret"}; !slices.Equal(approval.Grants.Deny, want) {
		t.Errorf("got deny %q after approval, want %q", approval.Grants.Deny, want)
	}
}

func TestAHostGrantMustNameAHost(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := writeConfigFile(path, "[grant]\nhost = [\"https://example.com/a\"]\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "grant.host") {
		t.Errorf("got %v, want a refusal naming the setting", err)
	}
}

func TestAProjectAsksForSkillsAndExcludesThemFreely(t *testing.T) {
	project := newProject(t, "[skill]\ninclude = [\"mine\"]\nexclude = [\"old\"]\n",
		"[skill]\ninclude = [\"skills\"]\nexclude = [\"unwanted\"]\n")
	settings := project.load()
	inUser := func(name string) string { return filepath.Join(project.directory, name) }
	inProject := func(name string) string { return filepath.Join(project.directory, "project", name) }

	if want := []string{inUser("mine")}; !slices.Equal(settings.Skills.Include, want) {
		t.Errorf("got skills %q before approval, want %q", settings.Skills.Include, want)
	}
	if want := []string{inUser("old"), inProject("unwanted")}; !slices.Equal(settings.Skills.Exclude, want) {
		t.Errorf("got exclusions %q, want %q", settings.Skills.Exclude, want)
	}
	approval := settings.WithApproval(settings.GetProjectRequest())
	if want := []string{inUser("mine"), inProject("skills")}; !slices.Equal(approval.Skills.Include, want) {
		t.Errorf("got skills %q after approval, want %q", approval.Skills.Include, want)
	}
}

func TestTheCommandLineReplacesWhatAProjectAsksFor(t *testing.T) {
	project := newProject(t, "[grant]\nread = [\"/srv/shared\"]\n",
		"[grant]\nread = [\"/srv/notes\"]\nwrite = [\"/srv/out\"]\nhost = [\"example.com\"]\n\n[skill]\ninclude = [\"/srv/skills\"]\n")

	replaced := project.load("grant.read=[]", `grant.host=["example.org"]`, "skill.include=[]")
	request := replaced.GetProjectRequest()
	if len(request.Grants.Read) > 0 || len(request.Hosts) > 0 || len(request.Skills) > 0 {
		t.Errorf("the project still asks for %+v", request)
	}
	if want := []string{"/srv/out"}; !slices.Equal(request.Grants.Write, want) {
		t.Errorf("got write %q, want the untouched %q", request.Grants.Write, want)
	}
	approval := replaced.WithApproval(request)
	if len(approval.Grants.Read) > 0 || !slices.Equal(approval.Grants.Hosts, []string{"example.org"}) {
		t.Errorf("got read %q and host %q after approval", approval.Grants.Read, approval.Grants.Hosts)
	}

	appended := project.load("grant.read+=/srv/more")
	approval = appended.WithApproval(appended.GetProjectRequest())
	if want := []string{"/srv/shared", "/srv/more", "/srv/notes"}; !slices.Equal(approval.Grants.Read, want) {
		t.Errorf("got read %q, want %q", approval.Grants.Read, want)
	}
}
