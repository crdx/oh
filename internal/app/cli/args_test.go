package cli

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/cycle"
	"crdx.org/oh/internal/app/model"
	"crdx.org/oh/internal/app/tr"
)

const helpProcessVariable = "OH_TEST_HELP_PROCESS"

var updateGoldens = flag.Bool("update", false, "write what was drawn back to the golden files")

func TestGoldenUsageMatchesTheGolden(t *testing.T) {
	if os.Getenv(helpProcessVariable) != "" {
		os.Args = []string{"oh", "--help"}
		Bind()
		return
	}

	//nolint:gosec // rerun this test binary as its help subprocess
	command := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestGoldenUsageMatchesTheGolden$")
	command.Env = append(os.Environ(), helpProcessVariable+"=1")
	output, err := command.CombinedOutput()
	var exitError *exec.ExitError
	if !errors.As(err, &exitError) || exitError.ExitCode() != 2 {
		t.Fatalf("help process returned %v", err)
	}

	goldenPath := filepath.Join("testdata", "usage.txt")
	if *updateGoldens {
		if err := os.MkdirAll(filepath.Dir(goldenPath), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(goldenPath, output, 0o600); err != nil { //nolint:gosec // fixed testdata path
			t.Fatal(err)
		}
		return
	}

	want, err := os.ReadFile(goldenPath) //nolint:gosec // fixed testdata path
	if err != nil {
		t.Fatal(err)
	}
	if string(output) != string(want) {
		t.Errorf("usage differs from %s\n--- got ---\n%s--- want ---\n%s", goldenPath, output, want)
	}
}

func modelCachePath() string {
	return filepath.Join(os.Getenv("XDG_STATE_HOME"), "models.json")
}

func seenModelsPath() string {
	return filepath.Join(os.Getenv("XDG_STATE_HOME"), "seen_models.json")
}

func bind(t *testing.T, arguments ...string) Input {
	t.Helper()

	originalArgs := os.Args
	t.Cleanup(func() { os.Args = originalArgs })

	os.Args = append([]string{"oh"}, arguments...)

	return *Bind()
}

func TestResumeArgumentsCarryTheSettingsAndTheForce(t *testing.T) {
	for _, test := range []struct {
		input Input
		want  []string
	}{
		{Input{}, []string{"-r", "able-dolphin"}},
		{Input{Settings: []string{"ui.currency=GBP", "agent.resync=2h"}}, []string{"--set=ui.currency=GBP", "--set=agent.resync=2h", "-r", "able-dolphin"}},
		{Input{IsForced: true}, []string{"--force", "-r", "able-dolphin"}},
	} {
		if got := test.input.ResumeArguments("able-dolphin"); !slices.Equal(got, test.want) {
			t.Errorf("got %q, want %q", got, test.want)
		}
	}
}

func TestLoginProviderIsOptional(t *testing.T) {
	withoutProvider := bind(t, "-L")
	if !withoutProvider.Login || withoutProvider.Provider != "" {
		t.Errorf("got %+v", withoutProvider)
	}

	withProvider := bind(t, "-L", "anthropic")
	if !withProvider.Login || withProvider.Provider != "anthropic" {
		t.Errorf("got %+v", withProvider)
	}
}

func parseOptions(t *testing.T, arguments ...string) Options {
	t.Helper()

	settledOptions, err := bind(t, arguments...).Parse(model.Choices(modelCachePath()), seenModelsPath(), model.Defaults{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	return settledOptions
}

func useCachedModels(t *testing.T) {
	t.Helper()

	t.Setenv("XDG_STATE_HOME", t.TempDir())

	path := modelCachePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}

	data := []byte(`{"version":6,"providers":{"opencode-go":{"models":[{"id":"deepseek-v4-pro","efforts":["high","max"],"output":384000,"wire":"completions"}]}}}`)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestEveryOptionIsRead(t *testing.T) {
	useCachedModels(t)

	parsedOptions := parseOptions(
		t,
		"-c", "r",
		"-m", "deepseek@hi",
		"-t", "read",
		"--tool", "grep",
		"Use", "the", "brief.",
	)

	if parsedOptions.Caps != caps.Read {
		t.Errorf("expected reading alone, got %s", parsedOptions.Caps.Flags())
	}

	wantSelection := model.Selection{Provider: model.OpencodeGoProvider, Model: "deepseek-v4-pro", Effort: "high"}
	if parsedOptions.Selection != wantSelection {
		t.Errorf("expected %s, got %s", wantSelection, parsedOptions.Selection)
	}

	if !slices.Equal(parsedOptions.Tools, []string{"read", "grep"}) {
		t.Errorf("expected read and grep, got %v", parsedOptions.Tools)
	}
	if parsedOptions.Message != "Use the brief." {
		t.Errorf("expected the caller's opening message, got %q", parsedOptions.Message)
	}

	id := "0347juX1xcrL9W0QKJe0cs"

	if parsedOptions := parseOptions(t, "-r", id); parsedOptions.Session != id || !parsedOptions.Resuming() {
		t.Errorf("expected the session, got %q", parsedOptions.Session)
	}
}

func useSeenModels(t *testing.T) {
	t.Helper()

	data := []byte(`{"version":2,"providers":{"opencode-go":[` +
		`{"id":"deepseek-v3-pro","efforts":["high","max"],"output":128000,"wire":"completions"},` +
		`{"id":"deepseek-v4-pro","efforts":["high","max"],"output":384000,"wire":"completions"}]}}`)
	if err := os.WriteFile(seenModelsPath(), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestModelSelectionNamesASupersededModelExactly(t *testing.T) {
	useCachedModels(t)
	useSeenModels(t)

	for writtenSelection, want := range map[string]model.Selection{
		"opencode-go/deepseek-v3-pro@max": {Provider: model.OpencodeGoProvider, Model: "deepseek-v3-pro", Effort: "max"},
		"deepseek-v3-pro":                 {Provider: model.OpencodeGoProvider, Model: "deepseek-v3-pro", Effort: "max"},
		"deepseek":                        {Provider: model.OpencodeGoProvider, Model: "deepseek-v4-pro", Effort: "max"},
		"deepseek-v4-pro@hi":              {Provider: model.OpencodeGoProvider, Model: "deepseek-v4-pro", Effort: "high"},
	} {
		if got := parseOptions(t, "-m", writtenSelection).Selection; got != want {
			t.Errorf("%s: expected %s, got %s", writtenSelection, want, got)
		}
	}

	for _, writtenSelection := range []string{"deepseek-v3", "deepseek-v3-pro@low"} {
		if _, err := bind(t, "-m", writtenSelection).Parse(model.Choices(modelCachePath()), seenModelsPath(), model.Defaults{}); err == nil {
			t.Errorf("expected %q to be refused", writtenSelection)
		}
	}
}

func TestModelSelectionRequiresModelAndEffort(t *testing.T) {
	for _, selection := range []string{"model", "model@", "@high", "model@high@extra"} {
		if _, err := (Input{Model: selection}).Parse(model.Choices(modelCachePath()), seenModelsPath(), model.Defaults{}); err == nil {
			t.Errorf("expected %q to be rejected", selection)
		}
	}
}

func TestANewConversationMayStartFromASession(t *testing.T) {
	parsedOptions := parseOptions(t, "--from", "chosen-lobster", "carry", "on")

	if !parsedOptions.StartingFromSession() || parsedOptions.SourceSession != "chosen-lobster" {
		t.Errorf("expected --from to name the source session, got %q", parsedOptions.SourceSession)
	}
	if parsedOptions.Resuming() {
		t.Error("expected starting from a session not to count as resuming")
	}
	if parsedOptions.Message != "carry on" {
		t.Errorf("expected the prompt beside --from, got %q", parsedOptions.Message)
	}
}

func TestForceAllowsStartupAndRestoresANamedSession(t *testing.T) {
	for _, argument := range []string{"-f", "--force"} {
		parsedOptions := parseOptions(t, "-r", "chosen-lobster", argument)
		if !parsedOptions.IsForced || parsedOptions.Session != "chosen-lobster" {
			t.Errorf("expected %s to force resuming the named session, got %+v", argument, parsedOptions)
		}
		if err := bind(t, "-r", "chosen-lobster", argument).Check(false); err != nil {
			t.Errorf("expected %s beside a named session to pass, got %v", argument, err)
		}
	}

	for _, arguments := range [][]string{{"-f"}, {"-r", "-f"}, {"--from", "chosen-lobster", "-f"}} {
		if err := bind(t, arguments...).Check(false); err != nil {
			t.Errorf("expected %v to allow forced startup, got %v", arguments, err)
		}
	}
}

func TestASessionMayBeResumedWithAPromptBesideIt(t *testing.T) {
	for _, argument := range []string{"-r", "--resume"} {
		parsedOptions := parseOptions(t, argument, "0347juX1xcrL9W0QKJe0cs", "carry", "on")

		if !parsedOptions.Resuming() {
			t.Errorf("expected %s to resume the session", argument)
		}

		if parsedOptions.Message != "carry on" {
			t.Errorf("expected the prompt beside %s, got %q", argument, parsedOptions.Message)
		}
	}
}

func TestTheVersionIsAskedForOnItsOwn(t *testing.T) {
	for _, argument := range []string{"--version", "-v"} {
		if !bind(t, argument).Version {
			t.Errorf("expected the version to be asked for by %s", argument)
		}
	}
}

func TestTheModelListIsAskedForOnItsOwn(t *testing.T) {
	for _, argument := range []string{"--list", "-l"} {
		if !bind(t, argument).List {
			t.Errorf("expected the model list to be asked for by %s", argument)
		}
	}
}

func TestTheSessionPickerIsAskedForByBareResumeOption(t *testing.T) {
	for _, argument := range []string{"-r", "--resume"} {
		if !bind(t, argument).IsSessionPicker {
			t.Errorf("expected a bare %s to ask for the session picker", argument)
		}
	}
}

func TestTheModelPickerIsAskedForByBareModelOption(t *testing.T) {
	for _, argument := range []string{"-m", "--model"} {
		input := bind(t, argument)
		if !input.IsModelPicker {
			t.Errorf("expected a bare %s to ask for the model picker", argument)
		}
		if input.Model != "" {
			t.Errorf("expected no model to be named by %s, got %q", argument, input.Model)
		}
	}
}

func TestAModelGivenToTheModelOptionIsNotThePicker(t *testing.T) {
	input := bind(t, "-m", "codex/gpt@high")

	if input.IsModelPicker {
		t.Error("expected a named model not to ask for the picker")
	}
	if input.Model != "codex/gpt@high" {
		t.Errorf("expected the named model, got %q", input.Model)
	}
}

func TestALeadingDashIsRefused(t *testing.T) {
	for _, arguments := range [][]string{{"-"}, {"-", "explain", "this"}, {"-p", "-"}, {"-r", "chosen-lobster", "-"}} {
		for _, isPromptPiped := range []bool{false, true} {
			if err := bind(t, arguments...).Check(isPromptPiped); err == nil || err.Error() != fmt.Sprintf(tr.StdinMarkerRefused, "-", "--") {
				t.Errorf("%q piped=%t: expected the dash to be refused, got %v", arguments, isPromptPiped, err)
			}
		}
	}
}

func TestADashAfterTheStartIsAWordOfThePrompt(t *testing.T) {
	for name, example := range map[string]struct {
		arguments []string
		want      string
	}{
		"within the prompt":           {arguments: []string{"what", "does", "-", "mean"}, want: "what does - mean"},
		"after the option terminator": {arguments: []string{"--", "-", "means", "stdin"}, want: "- means stdin"},
	} {
		input := bind(t, example.arguments...)
		if err := input.Check(false); err != nil {
			t.Errorf("%s: unexpected error: %v", name, err)
		}
		if got := parseOptions(t, example.arguments...).Message; got != example.want {
			t.Errorf("%s: got %q, want %q", name, got, example.want)
		}
	}
}

func TestTheOptionTerminatorIsNotPartOfThePrompt(t *testing.T) {
	for name, example := range map[string]struct {
		arguments []string
		want      string
	}{
		"before the prompt":        {arguments: []string{"--", "run", "ls", "-la"}, want: "run ls -la"},
		"within the prompt":        {arguments: []string{"run", "--", "ls", "-la"}, want: "run ls -la"},
		"before another delimiter": {arguments: []string{"--", "--"}, want: "--"},
	} {
		if got := parseOptions(t, example.arguments...).Message; got != example.want {
			t.Errorf("%s: got %q, want %q", name, got, example.want)
		}
	}
}

func TestOptionsAfterTheOptionTerminatorArePromptWords(t *testing.T) {
	parsedOptions := parseOptions(t, "--", "-r", "--from", "earlier-session")

	if parsedOptions.Resuming() || parsedOptions.StartingFromSession() {
		t.Error("expected option-like prompt words not to select a session")
	}
	if parsedOptions.Message != "-r --from earlier-session" {
		t.Errorf("got prompt %q", parsedOptions.Message)
	}
}

func TestTheSimulationIsRefusedBesideASessionOrAModel(t *testing.T) {
	if err := bind(t, "--demo").Check(false); err != nil {
		t.Errorf("unexpected error: %v", err)
	}

	for _, arguments := range [][]string{
		{"--demo", "-r", "earlier-session"},
		{"--demo", "-r"},
		{"--demo", "--from", "earlier-session"},
		{"--demo", "-m", "codex/model"},
		{"--demo", "-m"},
	} {
		if err := bind(t, arguments...).Check(false); err == nil {
			t.Errorf("expected %v to be refused", arguments)
		}
	}

	for _, arguments := range [][]string{{"--demo", "-r"}, {"--demo", "--from", "earlier-session"}} {
		err := bind(t, arguments...).Check(false)
		if want := "the simulation keeps nothing, so it has no session to resume or fork"; err == nil || err.Error() != want {
			t.Errorf("for %v got %v, want %q", arguments, err, want)
		}
	}
}

func TestTheIgnoredModelsAreAskedForAlongsideAnUpdate(t *testing.T) {
	input := bind(t, "-u", "-I")

	if !input.Update || !input.IsShowingIgnored {
		t.Errorf("expected both flags to be read, got Update=%v IsShowingIgnored=%v",
			input.Update, input.IsShowingIgnored)
	}
}

func TestTheIgnoredModelsAreAskedForAlongsideTheList(t *testing.T) {
	for _, arguments := range [][]string{{"-lI"}, {"-l", "-I"}, {"--list", "--ignored"}} {
		if input := bind(t, arguments...); !input.List || !input.IsShowingIgnored {
			t.Errorf("%v: expected both flags to be read, got List=%v IsShowingIgnored=%v",
				arguments, input.List, input.IsShowingIgnored)
		}
	}
}

func TestEveryModeTakesSettings(t *testing.T) {
	for _, arguments := range [][]string{
		{"-u"},
		{"-uI"},
		{"--update", "--ignored"},
		{"-l"},
		{"-lI"},
		{"--list"},
		{"-U"},
		{"-UJ"},
		{"--usage", "--json"},
		{"-L"},
		{"--login", "anthropic"},
		{"-m", "qwen"},
	} {
		input := bind(t, append([]string{"-s", "agent.model=a/b", "--set", "ui.currency=GBP"}, arguments...)...)
		if !slices.Equal(input.Settings, []string{"agent.model=a/b", "ui.currency=GBP"}) {
			t.Errorf("%v: got settings %q", arguments, input.Settings)
		}
		if !input.Update && !input.List && !input.Usage && !input.Login && input.Model == "" {
			t.Errorf("%v: no mode was read, got %+v", arguments, input.inputFlags)
		}
	}
}

func TestASettingInAShortFlagGroupIsKept(t *testing.T) {
	input := bind(t, "-s", "ui.currency=GBP", "-fsagent.model=a/b", "hello")
	if !slices.Equal(input.Settings, []string{"ui.currency=GBP", "agent.model=a/b"}) || !input.IsForced {
		t.Errorf("got settings %q, forced %t", input.Settings, input.IsForced)
	}
}

func TestLeadingSettingsAreSplitFromTheRest(t *testing.T) {
	settings, rest := LeadingSettings([]string{
		"-s", "a=1", "--set", "b=2", "--set=c=3", "-sd=4", "--ctl", "sessions", "-s", "e=5",
	})
	if !slices.Equal(settings, []string{"a=1", "b=2", "c=3", "d=4"}) {
		t.Errorf("got settings %q", settings)
	}
	if !slices.Equal(rest, []string{"--ctl", "sessions", "-s", "e=5"}) {
		t.Errorf("got rest %q", rest)
	}

	settings, rest = LeadingSettings([]string{"-s"})
	if len(settings) != 0 || !slices.Equal(rest, []string{"-s"}) {
		t.Errorf("a bare -s: got %q and %q", settings, rest)
	}
}

func TestWhateverIsLeftOverIsTheFirstThingSaid(t *testing.T) {
	parsedOptions := parseOptions(t, "why", "does", "the", "spinner", "stutter")

	if parsedOptions.Message != "why does the spinner stutter" {
		t.Errorf("expected the words back as one, got %q", parsedOptions.Message)
	}
}

func TestTheDefaultCapabilitiesAreReadingAndTheShell(t *testing.T) {
	parsedOptions := parseOptions(t)

	if got := parsedOptions.Caps.Flags(); got != "rx" {
		t.Errorf("expected rx, got %q", got)
	}
	if parsedOptions.WereCapsChosen {
		t.Error("expected the default capabilities to count as unchosen")
	}

	if parsedOptions.Message != "" {
		t.Errorf("expected nothing said, got %q", parsedOptions.Message)
	}

	if len(parsedOptions.Tools) != 0 {
		t.Errorf("expected every tool by default, got %v", parsedOptions.Tools)
	}
}

func TestCapabilitiesAreReadAsTheLettersTheyAreSpelledWith(t *testing.T) {
	for _, capString := range []string{"rxwsnlg", "glnswxr", "wxsnlg"} {
		currentCaps, err := caps.Parse(capString)
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", capString, err)
		}

		if got := currentCaps.Flags(); got != caps.AllFlags {
			t.Errorf("%s: expected it written back as %s, got %q", capString, caps.AllFlags, got)
		}
	}

	if _, err := caps.Parse("rwz"); err == nil {
		t.Error("expected a letter naming no capability to be refused")
	}
}

func TestConfiguredCustomGroupsAreReadAsCapabilities(t *testing.T) {
	input := Input{Caps: "rxa"}
	options, err := input.Parse(model.Choices(modelCachePath()), seenModelsPath(), model.Defaults{}, "ab")
	if err != nil {
		t.Fatal(err)
	}
	if options.Caps.Flags() != "rx" || options.GroupFlags != "a" {
		t.Errorf("got capabilities %q and groups %q", options.Caps.Flags(), options.GroupFlags)
	}
}

func TestReadingIsAlwaysGranted(t *testing.T) {
	grantedCaps, err := caps.Parse("")
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}

	if got := grantedCaps.Flags(); got != "r" {
		t.Errorf("expected r, got %q", got)
	}
}

func TestASessionCannotBeResumedAndUsedAsTheSourceTogether(t *testing.T) {
	input := Input{Session: "one", SourceSession: "another"}
	if _, err := input.Parse(model.Choices(modelCachePath()), seenModelsPath(), model.Defaults{}); err == nil {
		t.Error("expected an error")
	}
}

func TestAModeNamedOnTheCommandLineCountsAsChosen(t *testing.T) {
	opts := Input{Session: "one", Caps: "rx"}
	settledOptions, err := opts.Parse(model.Choices(modelCachePath()), seenModelsPath(), model.Defaults{})
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}

	if settledOptions.Caps.Has(caps.Write) {
		t.Error("expected writing to be held back")
	}
	if !settledOptions.WereCapsChosen {
		t.Error("expected the named capabilities to count as chosen")
	}
}

func TestTheYoloFlagWaivesTheSandbox(t *testing.T) {
	settledOptions, err := Input{Yolo: true}.Parse(model.Choices(modelCachePath()), seenModelsPath(), model.Defaults{})
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if !settledOptions.Yolo {
		t.Error("expected --yolo to waive the sandbox")
	}

	settledOptions, err = Input{}.Parse(model.Choices(modelCachePath()), seenModelsPath(), model.Defaults{})
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if settledOptions.Yolo {
		t.Error("expected a sandbox without --yolo")
	}
}

func TestTheYoloFlagTakesOnlyTheCapsItLeavesOpen(t *testing.T) {
	for _, flags := range []string{"", "l", "s", "slc"} {
		input := Input{Yolo: true, Caps: flags}
		if _, err := input.Parse(model.Choices(modelCachePath()), seenModelsPath(), model.Defaults{}, "c"); err != nil {
			t.Errorf("--yolo -c %q: unexpected error: %v", flags, err)
		}
	}

	for _, flags := range []string{"r", "x", "w", "n", "g", "rxl"} {
		input := Input{Yolo: true, Caps: flags}
		_, err := input.Parse(model.Choices(modelCachePath()), seenModelsPath(), model.Defaults{}, "c")
		if err == nil || !strings.Contains(err.Error(), "--caps takes only sl and custom tool groups") {
			t.Errorf("--yolo -c %q: got %v, want the confined caps refused", flags, err)
		}
	}

	if _, err := (Input{Caps: "rxw"}).Parse(model.Choices(modelCachePath()), seenModelsPath(), model.Defaults{}); err != nil {
		t.Errorf("a sandboxed session refused its caps: %v", err)
	}
}

func TestOnlyANewSessionInheritsAWaivedSandbox(t *testing.T) {
	if !bind(t, "--yolo").ForTransition(cycle.Transition{Kind: cycle.NewSession}).Yolo {
		t.Error("the next session lost the inherited sandbox waiver")
	}
	if !bind(t).ForTransition(cycle.Transition{Kind: cycle.NewSession, IsYolo: true}).Yolo {
		t.Error("the next session lost its own sandbox waiver")
	}
	if bind(t).ForTransition(cycle.Transition{Kind: cycle.NewSession}).Yolo {
		t.Error("a sandboxed session gained a sandbox waiver")
	}
	if bind(t, "--yolo").ForPickedSession("chosen-session").Yolo {
		t.Error("a resumed session should take its confinement from its own journal")
	}
}

func TestAnOptionIsDescribedAsTheHelpDescribesIt(t *testing.T) {
	for name, want := range map[string]string{
		"-m":        "Pick which model to use",
		"--model":   "Pick which model to use",
		"--yolo":    "Run outside the sandbox",
		"-t":        "Replace current toolbox",
		"--missing": "",
	} {
		if got := OptionDescription(name); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}

func TestAHeadlessSessionNamesOnlyToolsThatWorkAlone(t *testing.T) {
	if err := bind(t, "-p", "-t", "read", "-t", "bash", "hello").Check(false); err != nil {
		t.Errorf("refused tools a headless session offers: %v", err)
	}
	if err := bind(t, "-p", "-t", "read", "-t", "task", "hello").Check(false); err == nil || !strings.Contains(err.Error(), "cannot offer task") {
		t.Errorf("got %v, want task control refused", err)
	}
	if err := bind(t, "-t", "task", "hello").Check(false); err != nil {
		t.Errorf("an interactive session refused task control: %v", err)
	}
}

func TestAShortFlagGroupResumesWhicheverOrderItsFlagsTake(t *testing.T) {
	for _, arguments := range [][]string{
		{"-fr", "chosen-lobster"},
		{"-rf", "chosen-lobster"},
		{"-f", "-r", "chosen-lobster"},
		{"-r", "chosen-lobster", "-f"},
	} {
		input := bind(t, arguments...)
		if input.Session != "chosen-lobster" || !input.IsForced || input.IsSessionPicker || len(input.Message) > 0 {
			t.Errorf("%v resumed %q, forced %t, picker %t, prompt %q", arguments, input.Session, input.IsForced, input.IsSessionPicker, input.Message)
		}
	}

	printed := bind(t, "-prf", "chosen-lobster", "carry", "on")
	if !printed.IsPrinting || !printed.IsForced || printed.Session != "chosen-lobster" || strings.Join(printed.Message, " ") != "carry on" {
		t.Errorf("a printed forced resume bound as %+v", printed.inputFlags)
	}

	if picked := bind(t, "-fr"); !picked.IsSessionPicker || !picked.IsForced {
		t.Errorf("a group ending in -r opened no picker: %+v", picked.inputFlags)
	} else if err := picked.Check(false); err != nil {
		t.Errorf("expected forcing the picker to be allowed, got %v", err)
	}
}

func TestAShortFlagGroupWithAValueIsLeftWhole(t *testing.T) {
	parsedOptions := parseOptions(t, "-crx", "hello")
	if parsedOptions.Caps.Flags() != "rx" || parsedOptions.Message != "hello" {
		t.Errorf("caps %q and prompt %q", parsedOptions.Caps.Flags(), parsedOptions.Message)
	}

	if got := splitShortFlagGroups([]string{"oh", "-rm", "--", "-fr"}); !slices.Equal(got, []string{"oh", "-rm", "--", "-fr"}) {
		t.Errorf("got %q", got)
	}
}

func TestForceIsInheritedAcrossSessionTransitions(t *testing.T) {
	transition := cycle.Transition{Kind: cycle.NewSession}
	for _, arguments := range [][]string{{"-f"}, {"--force"}, {"-fr"}, {"-pf", "hello"}} {
		if !bind(t, arguments...).ForTransition(transition).IsForced {
			t.Errorf("force was not inherited from %q", arguments)
		}
	}
	for _, arguments := range [][]string{{"--", "--force"}, {"--tool=--force"}, {"--from=-f"}, {"--caps=-f"}} {
		if bind(t, arguments...).ForTransition(transition).IsForced {
			t.Errorf("force was inherited from a prompt or value in %q", arguments)
		}
	}
}

func TestSettingsAreBoundInOrder(t *testing.T) {
	input := bind(t, "-s", "grants.read=[]", "--set", "grants.read+=~/notes", "--set=ui.currency=GBP", "hello")
	want := []string{"grants.read=[]", "grants.read+=~/notes", "ui.currency=GBP"}
	if !slices.Equal(input.Settings, want) || strings.Join(input.Message, " ") != "hello" {
		t.Errorf("got settings %q and prompt %q", input.Settings, input.Message)
	}
}

func TestSettingsAreInheritedAcrossSessionTransitions(t *testing.T) {
	transition := cycle.Transition{Kind: cycle.NewSession}
	arguments := []string{"-r", "-s", "grants.read=[]", "--set", "ui.currency=GBP", "--set=input.nudge=go", "-sui.grouping=[]", "hello"}
	want := []string{"grants.read=[]", "ui.currency=GBP", "input.nudge=go", "ui.grouping=[]"}
	if next := bind(t, arguments...).ForTransition(transition); !slices.Equal(next.Settings, want) {
		t.Errorf("inherited settings %q, want %q", next.Settings, want)
	}
	for _, arguments := range [][]string{{"--", "-s", "ui.currency=GBP"}, {"--caps=-s"}, {"-m", "x", "--tool=-s"}} {
		if next := bind(t, arguments...).ForTransition(transition); len(next.Settings) != 0 {
			t.Errorf("inherited prompt or value %q as %q", arguments, next.Settings)
		}
	}
}

func TestANewSessionUsesTheTypedSelectionAndLeavesTheOldInputBehind(t *testing.T) {
	current := bind(t, "--print", "-m", "another-model", "-c", "rx", "-t", "grep", "old prompt")
	selection := model.Selection{Provider: "opencode-go", Model: "a-model", Effort: "high"}
	next := current.ForTransition(cycle.Transition{
		Kind: cycle.NewSession, Selection: selection, CapFlags: "r", Tools: []string{"read"}, SourceSessionName: "old-session",
	})
	options, err := next.Parse(nil, "", model.Defaults{})
	if err != nil {
		t.Fatal(err)
	}
	if options.Selection != selection || options.SourceSession != "old-session" || options.IsPrinting || options.Message != "" ||
		options.Caps != caps.Read || !slices.Equal(options.Tools, []string{"read"}) || !next.HasRequestedModel() {
		t.Fatalf("the new session used the wrong options: %+v", options)
	}
}

func TestPickingASessionKeepsOnlyTheResumeArguments(t *testing.T) {
	input := bind(t, "--yolo", "--from", "another-session", "-c", "l", "-fr", "-s", "ui.currency=GBP", "--", "a prompt")
	input = input.ForPickedSession("picked-session")
	want := inputFlags{Session: "picked-session", IsForced: true, Settings: []string{"ui.currency=GBP"}}
	if !reflect.DeepEqual(input.inputFlags, want) {
		t.Fatalf("the picker passed the wrong options to resume: %+v", input.inputFlags)
	}
	next := input.ForTransition(cycle.Transition{Kind: cycle.NewSession})
	if next.Yolo || !next.IsForced || !slices.Equal(next.Settings, want.Settings) || next.Session != "" {
		t.Errorf("a later new session inherited %+v", next.inputFlags)
	}
}
