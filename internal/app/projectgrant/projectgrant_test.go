package projectgrant

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/approval"
	"crdx.org/oh/internal/app/config"
	"crdx.org/oh/internal/app/link"
	"crdx.org/oh/internal/app/permission"
	"crdx.org/oh/internal/app/shell"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/internal/golden"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/style"
)

type fixture struct {
	t         *testing.T
	home      string
	workspace string
	storePath string
	caps      string
	skills    []string
	hosts     []string
	tools     []config.ProjectTool
	screen    bytes.Buffer
	warnings  bytes.Buffer
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	self := &fixture{
		t:         t,
		home:      home,
		workspace: filepath.Join(home, "project"),
		storePath: filepath.Join(home, "state", "project-grants.json"),
	}
	self.makeDirectory("project")
	return self
}

func (self *fixture) path(name string) string {
	return filepath.Join(self.home, name)
}

func (self *fixture) makeDirectory(name string) {
	self.t.Helper()

	if err := os.Mkdir(self.path(name), 0o700); err != nil {
		self.t.Fatal(err)
	}
}

func (self *fixture) pointOutputAt(target string) {
	self.t.Helper()

	_ = os.Remove(self.path("project/out"))
	if err := os.Symlink(self.path(target), self.path("project/out")); err != nil {
		self.t.Fatal(err)
	}
}

func (self *fixture) options(requested shell.Paths) Options {
	return Options{
		StorePath: self.storePath,
		Workspace: work.At(self.workspace),
		Request:   config.ProjectRequest{Grants: requested, Caps: self.caps, Skills: self.skills, Hosts: self.hosts, Tools: self.tools},
		Warnings:  &self.warnings,
	}
}

func (self *fixture) answer(requested shell.Paths, choice approval.Choice) shell.Paths {
	self.t.Helper()

	options := self.options(requested)
	options.CanAsk = true
	options.Ask = func(prompt approval.Prompt) (approval.Choice, error) {
		self.draw(prompt)
		return choice, nil
	}
	return self.review(options)
}

func writeCommand(t *testing.T, setting any) config.ToolCommand {
	t.Helper()

	var command config.ToolCommand
	if err := command.UnmarshalTOML(setting); err != nil {
		t.Fatal(err)
	}
	return command
}

func (self *fixture) draw(prompt approval.Prompt) {
	control := approval.Control{Broker: approval.NewBroker()}
	defer control.Open()()

	go func() { _ = control.Broker.Ask(self.t.Context(), permission.Setting{}, prompt) }()
	<-control.GetChanges()
	control.Refresh(true)
	for _, row := range append(control.RenderRows(72, link.Roots{}), "") {
		self.screen.WriteString(row)
		self.screen.WriteString("\n")
	}
	control.Press(key.Key{Code: key.Escape})
}

func (self *fixture) startQuietly(requested shell.Paths) shell.Paths {
	self.t.Helper()

	options := self.options(requested)
	options.CanAsk = true
	options.Ask = func(approval.Prompt) (approval.Choice, error) {
		self.t.Fatalf("approved access was asked about again:\n%s", self.screen.String())
		return approval.Deny, nil
	}
	return self.review(options)
}

func (self *fixture) startUnattended(requested shell.Paths) shell.Paths {
	self.t.Helper()

	return self.review(self.options(requested))
}

func (self *fixture) review(options Options) shell.Paths {
	self.t.Helper()

	granted, err := Review(options)
	if err != nil {
		self.t.Fatal(err)
	}
	return granted.Grants
}

func requirePaths(t *testing.T, got shell.Paths, want shell.Paths) {
	t.Helper()

	for i, list := range shell.GetGrantLists(&got) {
		wantPaths := *shell.GetGrantLists(&want)[i].Paths
		if len(*list.Paths)+len(wantPaths) > 0 && !reflect.DeepEqual(*list.Paths, wantPaths) {
			t.Errorf("got %s %v, want %v", list.Kind, *list.Paths, wantPaths)
		}
	}
}

func TestGoldenTheApprovalQuestion(t *testing.T) {
	self := newFixture(t)
	requested := shell.Paths{
		Read:  []string{self.path("notes")},
		Write: []string{self.path(".cache/go")},
		Exec:  []string{self.path("tools")},
		Path:  []string{self.path("bin")},
		Home:  []string{self.path(".gitconfig")},
	}

	self.caps = "wna"
	self.skills = []string{self.path("skills")}
	self.hosts = []string{"proxy.golang.org", "*.example.com:443"}
	self.tools = []config.ProjectTool{{Name: "deploy", Command: writeCommand(t, "./scripts/deploy.sh --all"), Digest: "1"}}
	self.screen.WriteString("--- the first start, declined ---\n")
	self.answer(requested, approval.Deny)
	self.screen.WriteString("--- the next start, approved ---\n")
	self.answer(requested, approval.Allow)
	self.screen.WriteString("--- after additions, with an edited script ---\n")
	self.tools[0].Digest = "2"
	self.tools = append(
		self.tools,
		config.ProjectTool{Name: "lint", Command: writeCommand(t, "make lint\nrm -rf ~"), Digest: "1"},
		config.ProjectTool{Name: "a\x1b[2K b", Command: writeCommand(t, []any{"python3", "build.py", "a \"b\""}), Digest: "1"},
	)
	self.caps = "wnagl"
	requested.Write = append(requested.Write, self.path(".ssh"), self.path("\x1b[2Ksafe\u202e\nread  ~/notes"))
	self.answer(requested, approval.Deny)
	self.screen.WriteString("--- with nobody to ask ---\n")
	self.startUnattended(requested)
	self.screen.WriteString(style.Strip(self.warnings.String()))

	golden.Assert(t, "question.screen", self.screen.String())
}

func TestOnlyApprovedAccessIsGranted(t *testing.T) {
	self := newFixture(t)
	first := shell.Paths{Read: []string{self.path("notes")}, Write: []string{self.path("cache")}}

	requirePaths(t, self.startUnattended(first), shell.Paths{})
	requirePaths(t, self.answer(first, approval.Deny), shell.Paths{})
	requirePaths(t, self.answer(first, approval.Allow), first)
	requirePaths(t, self.startQuietly(first), first)

	widened := shell.Paths{Read: first.Read, Write: []string{self.path("cache"), self.path("notes")}}
	requirePaths(t, self.answer(widened, approval.Deny), first)
	requirePaths(t, self.startUnattended(widened), first)

	narrowed := shell.Paths{Read: first.Read}
	requirePaths(t, self.startQuietly(narrowed), narrowed)
}

func TestAccessAllowedOnceIsAskedAboutAgain(t *testing.T) {
	self := newFixture(t)
	first := shell.Paths{Read: []string{self.path("notes")}}
	widened := shell.Paths{Read: first.Read, Write: []string{self.path("cache")}}

	requirePaths(t, self.answer(first, approval.AllowOnce), first)
	requirePaths(t, self.startUnattended(first), shell.Paths{})

	requirePaths(t, self.answer(first, approval.Allow), first)
	requirePaths(t, self.answer(widened, approval.AllowOnce), widened)
	requirePaths(t, self.startUnattended(widened), first)
}

func TestOnlyApprovedCapabilitiesAreGranted(t *testing.T) {
	self := newFixture(t)
	self.caps = "w"
	self.answer(shell.Paths{}, approval.Allow)

	options := self.options(shell.Paths{})
	options.Request.Caps = "wn"
	granted, err := Review(options)
	if err != nil {
		t.Fatal(err)
	}
	if granted.Caps != "w" {
		t.Errorf("got capabilities %q, want only the approved ones", granted.Caps)
	}
}

func TestAnApprovalBelongsToOneProject(t *testing.T) {
	self := newFixture(t)
	requested := shell.Paths{Read: []string{self.path("notes")}}
	self.answer(requested, approval.Allow)

	original := self.workspace
	self.makeDirectory("copy")
	self.workspace = self.path("copy")
	requirePaths(t, self.startUnattended(requested), shell.Paths{})
	self.answer(requested, approval.Allow)

	self.workspace = original
	requirePaths(t, self.startQuietly(requested), requested)
}

func TestAnApprovedLinkThatIsRepointedNeedsApprovingAgain(t *testing.T) {
	self := newFixture(t)
	self.makeDirectory("cache")
	self.makeDirectory("secrets")
	self.pointOutputAt("cache")
	requested := shell.Paths{Write: []string{self.path("project/out")}, Home: []string{self.path("project/out")}}

	requirePaths(t, self.answer(requested, approval.Allow), requested)
	if !strings.Contains(self.screen.String(), "~/cache") {
		t.Errorf("the question did not name where the link leads:\n%s", self.screen.String())
	}

	self.pointOutputAt("secrets")
	requirePaths(t, self.startUnattended(requested), shell.Paths{})
}

func TestAPlainDirectoryReplacedByALinkNeedsApprovingAgain(t *testing.T) {
	self := newFixture(t)
	self.makeDirectory("project/out")
	self.makeDirectory("secrets")
	requested := shell.Paths{Write: []string{self.path("project/out")}}

	requirePaths(t, self.answer(requested, approval.Allow), requested)
	self.pointOutputAt("secrets")
	requirePaths(t, self.startUnattended(requested), shell.Paths{})
}

func TestALinkRepointedWhileTheQuestionIsOpenIsNotGranted(t *testing.T) {
	self := newFixture(t)
	self.makeDirectory("cache")
	self.makeDirectory("secrets")
	self.pointOutputAt("cache")
	options := self.options(shell.Paths{Write: []string{self.path("project/out")}})
	options.CanAsk = true
	options.Ask = func(approval.Prompt) (approval.Choice, error) {
		self.pointOutputAt("secrets")
		return approval.Allow, nil
	}

	requirePaths(t, self.review(options), shell.Paths{})
}

func TestAnUnreadableStoreStopsTheStart(t *testing.T) {
	self := newFixture(t)
	self.makeDirectory("state")
	if err := os.WriteFile(self.storePath, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := Review(self.options(shell.Paths{Read: []string{self.path("notes")}}))
	if err == nil || !strings.Contains(err.Error(), self.storePath) {
		t.Errorf("got %v, want a refusal naming the unreadable store", err)
	}
	if _, err := Review(self.options(shell.Paths{})); err != nil {
		t.Errorf("a project that asks for nothing was stopped by the store: %v", err)
	}
}
