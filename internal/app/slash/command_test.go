package slash_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/slash"
)

func TestRegistryFindsACommandAndItsArguments(t *testing.T) {
	registry := mustRegistry(t,
		mustSet(t, "/", slash.Command{Name: "open", Run: commandHandler}),
		mustSet(t, "//", slash.Command{Name: "open", Run: commandHandler}),
	)

	invocation, found := registry.Find("  //open session-chat  ")
	if !found {
		t.Fatal("expected //open to be found")
	}
	if invocation.Name != "//open" || invocation.Usage != "//open" || invocation.Command.Name != "open" {
		t.Errorf("got invocation %+v", invocation)
	}
	if !slices.Equal(invocation.Arguments.Fields, []string{"session-chat"}) || invocation.Arguments.Text != "session-chat" {
		t.Errorf("got arguments %+v", invocation.Arguments)
	}
	if _, found := registry.Find("/opening"); found {
		t.Error("expected /opening not to match /open")
	}
}

func TestRegistryKeepsTheWhitespaceWithinAnArgument(t *testing.T) {
	registry := mustRegistry(t, mustSet(t, "//", slash.Command{Name: "add", Run: commandHandler}))

	invocation, found := registry.Find("  //add  first line\n\n  - one\n  - two  \n")
	if !found {
		t.Fatal("expected //add to be found")
	}
	if !slices.Equal(invocation.Arguments.Fields, []string{"first", "line", "-", "one", "-", "two"}) {
		t.Errorf("got fields %q", invocation.Arguments.Fields)
	}
	want := "first line\n\n  - one\n  - two"
	if invocation.Arguments.Text != want {
		t.Errorf("got text %q, want %q", invocation.Arguments.Text, want)
	}
}

func TestAnAttachedArgumentMayFollowTheNameWithOrWithoutASpace(t *testing.T) {
	registry := mustRegistry(t, mustSet(t, "/",
		slash.Command{Name: "!", Run: commandHandler}.WithAttachedArgument("<command>"),
		slash.Command{Name: "open", Run: commandHandler},
	))

	for _, input := range []string{"/!ls -la /tmp", "/! ls -la /tmp", "  /!   ls -la /tmp  "} {
		invocation, found := registry.Find(input)
		if !found {
			t.Fatalf("Find(%q) did not find the command", input)
		}
		if invocation.Name != "/!" || invocation.Usage != "/! <command>" {
			t.Errorf("Find(%q) got invocation %+v", input, invocation)
		}
		if invocation.Arguments.Text != "ls -la /tmp" {
			t.Errorf("Find(%q) got text %q", input, invocation.Arguments.Text)
		}
		if !slices.Equal(invocation.Arguments.Fields, []string{"ls", "-la", "/tmp"}) {
			t.Errorf("Find(%q) got fields %q", input, invocation.Arguments.Fields)
		}
	}

	invocation, found := registry.Find("/!")
	if !found {
		t.Fatal("expected a bare /! to be found")
	}
	if invocation.Arguments.Text != "" || len(invocation.Arguments.Fields) != 0 {
		t.Errorf("got arguments %+v", invocation.Arguments)
	}
}

func TestAnAttachedArgumentDoesNotSwallowALongerName(t *testing.T) {
	registry := mustRegistry(t, mustSet(t, "/",
		slash.Command{Name: "!", Run: commandHandler}.WithAttachedArgument("<command>"),
		slash.Command{Name: "!!", Run: commandHandler}.WithAttachedArgument("<command>"),
	))

	invocation, found := registry.Find("/!!echo hello")
	if !found {
		t.Fatal("expected /!! to be found")
	}
	if invocation.Name != "/!!" || invocation.Arguments.Text != "echo hello" {
		t.Errorf("got invocation %+v with arguments %+v", invocation, invocation.Arguments)
	}
}

func TestAnAttachedArgumentIsNotOfferedAsACompletion(t *testing.T) {
	registry := mustRegistry(t, mustSet(t, "/",
		slash.Command{Name: "!", Run: commandHandler}.WithAttachedArgument("<command>"),
		slash.Command{Name: "conf", Run: commandHandler},
	))

	assertCompletions(t, registry, "/", []string{"/conf"})
	for _, prefix := range []string{"/!", "/!ls"} {
		if registry.Completes(prefix) {
			t.Errorf("Completes(%q) held for an attached command", prefix)
		}
	}
}

func TestAnAttachedNameLeavesALongerCommandToComplete(t *testing.T) {
	registry := mustRegistry(t, mustSet(t, "/",
		slash.Command{Name: "!", Run: commandHandler}.WithAttachedArgument("<command>"),
		slash.Command{Name: "!status", Run: commandHandler},
	))

	assertCompletions(t, registry, "/!s", []string{"/!status"})
}

func TestSetRejectsInvalidDefinitions(t *testing.T) {
	tests := map[string]struct {
		prefix  string
		command slash.Command
	}{
		"empty prefix":    {command: slash.Command{Name: "open", Run: commandHandler}},
		"spaced prefix":   {prefix: "/ ", command: slash.Command{Name: "open", Run: commandHandler}},
		"empty name":      {prefix: "/", command: slash.Command{Run: commandHandler}},
		"prefixed name":   {prefix: "/", command: slash.Command{Name: "/open", Run: commandHandler}},
		"spaced name":     {prefix: "/", command: slash.Command{Name: "open file", Run: commandHandler}},
		"missing handler": {prefix: "/", command: slash.Command{Name: "open"}},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := slash.NewCommandSet(test.prefix, test.command); err == nil {
				t.Error("expected invalid definition to return an error")
			}
		})
	}
}

func TestSetRejectsDuplicateNames(t *testing.T) {
	if _, err := slash.NewCommandSet(
		"/",
		slash.Command{Name: "open", Run: commandHandler},
		slash.Command{Name: "open", Run: commandHandler},
	); err == nil {
		t.Error("expected duplicate command name to return an error")
	}
}

func TestRegistryRejectsDuplicatePrefixes(t *testing.T) {
	first := mustSet(t, "/", slash.Command{Name: "open", Run: commandHandler})
	second := mustSet(t, "/", slash.Command{Name: "copy", Run: commandHandler})
	if _, err := slash.NewRegistry(first, second); err == nil {
		t.Error("expected duplicate prefix to return an error")
	}
}

func TestReplacingACommandSetKeepsTheOtherPrefixes(t *testing.T) {
	registry := mustRegistry(t,
		mustSet(t, "/", slash.Command{Name: "open", Run: commandHandler}),
		mustSet(t, "//", slash.Command{Name: "old", Run: commandHandler}),
	)

	replacement := mustSet(t, "//", slash.Command{Name: "new", Run: commandHandler})
	if err := registry.ReplaceCommandSet(replacement); err != nil {
		t.Fatal(err)
	}
	if _, found := registry.Find("//old"); found {
		t.Error("found the replaced command")
	}
	for _, command := range []string{"/open", "//new"} {
		if _, found := registry.Find(command); !found {
			t.Errorf("did not find %s", command)
		}
	}
}

func TestReplacingAnUnregisteredCommandSetIsRefused(t *testing.T) {
	registry := mustRegistry(t, mustSet(t, "/"))
	if err := registry.ReplaceCommandSet(mustSet(t, "//")); err == nil {
		t.Error("expected the unregistered prefix to be refused")
	}
}

func commandHandler(slash.Context, slash.Arguments) error {
	return nil
}

func TestCompletionsListNamesWithinTheLongestPrefix(t *testing.T) {
	registry := mustRegistry(t,
		mustSet(t, "/",
			slash.Command{Name: "conf", Run: commandHandler},
			slash.Command{Name: "copy", Run: commandHandler},
			slash.Command{Name: "open", Run: commandHandler},
		),
		mustSet(t, "//",
			slash.Command{Name: "review", Run: commandHandler},
			slash.Command{Name: "rewrite", Run: commandHandler},
		),
	)

	assertCompletions(t, registry, "/co", []string{"/conf", "/copy"})
	assertCompletions(t, registry, "//re", []string{"//review", "//rewrite"})
	assertCompletions(t, registry, "/op", []string{"/open"})
	assertCompletions(t, registry, "/missing", nil)
	assertCompletions(t, registry, "//missing", nil)

	for _, prefix := range []string{"", "hello", "/open argument", "/tmp/notes.md", "//a/b"} {
		if registry.Completes(prefix) {
			t.Errorf("Completes(%q) unexpectedly held", prefix)
		}
	}
}

func TestCompletionReadsDynamicArgumentsWhenAsked(t *testing.T) {
	arguments := []string{"first"}
	registry := mustRegistry(t, mustSet(t, "/",
		slash.Command{Name: "revoke", Run: commandHandler}.
			WithListedArguments(func() []string { return slices.Clone(arguments) }).
			WithArgumentUsage("<path>"),
	))

	assertCompletions(t, registry, "/revoke ", []string{"/revoke first"})
	arguments = []string{"second"}
	assertCompletions(t, registry, "/revoke ", []string{"/revoke second"})
}

func TestCompletionOffersFurtherArgumentsWithoutThoseAlreadyWritten(t *testing.T) {
	registry := mustRegistry(t, mustSet(t, "/",
		slash.Command{Name: "revoke", Run: commandHandler}.
			WithArguments("/first", "/second", "8080").
			WithManyArguments(),
	))

	assertCompletions(t, registry, "/revoke ", []string{"/revoke /first", "/revoke /second", "/revoke 8080"})
	assertCompletions(t, registry, "/revoke 8080 ", []string{"/revoke 8080 /first", "/revoke 8080 /second"})
	assertCompletions(t, registry, "/revoke 8080 /first /", []string{"/revoke 8080 /first /second"})
	assertCompletions(t, registry, "/revoke /unknown  8", []string{"/revoke /unknown  8080"})
	if registry.Completes("/revoke /first /second 8080 ") {
		t.Error("Completes held with every argument already written")
	}
}

func TestACommandCompletingItsOwnArgumentsIsToldWhatWasWritten(t *testing.T) {
	type request struct {
		writtenArguments []string
		partial          string
	}
	var requests []request
	registry := mustRegistry(t, mustSet(t, "/",
		slash.Command{Name: "task", Run: commandHandler}.
			WithArgumentCompletion(func(writtenArguments []string, partial string) []string {
				requests = append(requests, request{writtenArguments: writtenArguments, partial: partial})
				if len(writtenArguments) == 1 {
					return []string{"zebra", "aardvark"}
				}
				return nil
			}),
	))

	assertCompletions(t, registry, "/task stop  z", []string{"/task stop  zebra", "/task stop  aardvark"})
	if registry.Completes("/task ") {
		t.Error("Completes held where the command completed nothing")
	}
	want := request{writtenArguments: []string{"stop"}, partial: "z"}
	if len(requests) == 0 || !slices.Equal(requests[0].writtenArguments, want.writtenArguments) || requests[0].partial != want.partial {
		t.Errorf("got requests %+v, want %+v first", requests, want)
	}

	wantCommand := []slash.Completion{{Text: "/task", Label: "/task", TakesArguments: true}}
	if got := registry.ListCompletions("/ta"); !slices.Equal(got, wantCommand) {
		t.Errorf("got %+v, want %+v", got, wantCommand)
	}
}

func TestCompletionOffersOneArgumentToACommandThatTakesOne(t *testing.T) {
	registry := mustRegistry(t, mustSet(t, "/",
		slash.Command{Name: "copy", Run: commandHandler}.WithArguments("session-dir", "session-id"),
	))

	if registry.Completes("/copy session-dir ") {
		t.Error("Completes held for a second argument to a command that takes one")
	}
}

func TestCompletionsListMatchingArguments(t *testing.T) {
	registry := mustRegistry(t, mustSet(t, "/",
		slash.Command{Name: "ask", Run: commandHandler}.WithArgumentUsage("<args>"),
		slash.Command{Name: "browse", Run: commandHandler}.WithArguments("config-dir", "session-dir"),
		slash.Command{Name: "conf", Run: commandHandler},
		slash.Command{Name: "copy", Run: commandHandler}.WithArguments("session-name", "session-id", "session-dir"),
		slash.Command{Name: "open", Run: commandHandler}.WithArguments("session-log", "session-chat"),
	))

	assertCompletions(t, registry, "/copy ", []string{
		"/copy session-dir",
		"/copy session-id",
		"/copy session-name",
	})
	assertCompletions(t, registry, "/open session-", []string{
		"/open session-chat",
		"/open session-log",
	})
	assertCompletions(t, registry, "/browse c", []string{"/browse config-dir"})

	for _, prefix := range []string{
		"/ask ",
		"/conf ",
		"/open session-log extra",
		"/missing anything",
	} {
		if registry.Completes(prefix) {
			t.Errorf("Completes(%q) unexpectedly held", prefix)
		}
	}
}

func TestACompletionNamesWhatItCompletes(t *testing.T) {
	registry := mustRegistry(t, mustSet(t, "/",
		slash.Command{Name: "conf", Description: "Edit the config.", Run: commandHandler},
		slash.Command{Name: "copy", Run: commandHandler}.WithArguments("session-name"),
	))

	want := []slash.Completion{
		{Text: "/conf", Label: "/conf", Description: "Edit the config.", IsFinal: true},
		{Text: "/copy", Label: "/copy", TakesArguments: true},
	}
	if got := registry.ListCompletions("/co"); !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}

	wantArguments := []slash.Completion{{Text: "/copy session-name", Label: "session-name"}}
	if got := registry.ListCompletions("/copy s"); !slices.Equal(got, wantArguments) {
		t.Errorf("got %+v, want %+v", got, wantArguments)
	}
}

func TestExplicitArgumentUsageAppearsInACompletion(t *testing.T) {
	set := mustSet(t, "//",
		slash.Command{Name: "optional", Run: commandHandler}.WithArgumentUsage("[<args>]"),
		slash.Command{Name: "required", Run: commandHandler}.WithArgumentUsage("<args>"),
		slash.Command{Name: "targets", Run: commandHandler}.
			WithArguments("one", "two").
			WithArgumentUsage("{one|two}").
			WithCompletionUsage("<target>"),
	)
	registry := mustRegistry(t, set)

	want := []slash.Completion{
		{Text: "//optional", Label: "//optional [<args>]", TakesArguments: true},
		{Text: "//required", Label: "//required <args>", TakesArguments: true},
		{Text: "//targets", Label: "//targets <target>", TakesArguments: true},
	}
	if got := registry.ListCompletions("//"); !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}

	wantUsages := []string{"//optional [<args>]", "//required <args>", "//targets {one|two}"}
	if got := set.ListUsages(); !slices.Equal(got, wantUsages) {
		t.Errorf("got usages %v, want %v", got, wantUsages)
	}
}

func assertCompletions(t *testing.T, registry slash.Registry, prefix string, wants []string) {
	t.Helper()

	if !registry.Completes(prefix) {
		t.Fatalf("Completes(%q) did not hold", prefix)
	}

	var got []string
	for _, completion := range registry.ListCompletions(prefix) {
		got = append(got, completion.Text)
	}
	if !slices.Equal(got, wants) {
		t.Errorf("ListCompletions(%q) got %q, want %q", prefix, got, wants)
	}
}

func TestCommandNameRecognisesRegisteredPrefixes(t *testing.T) {
	registry := mustRegistry(t,
		mustSet(t, "/"),
		mustSet(t, "//"),
	)

	for input, want := range map[string]string{
		"/unknown":        "/unknown",
		" /unknown arg ":  "/unknown",
		"//unknown":       "//unknown",
		" //unknown arg ": "//unknown",
	} {
		name, found := registry.FindCommandName(input)
		if !found || name != want {
			t.Errorf("FindCommandName(%q) got %q and %t", input, name, found)
		}
	}

	for _, input := range []string{"", "hello", "not/a/command"} {
		if name, found := registry.FindCommandName(input); found {
			t.Errorf("FindCommandName(%q) unexpectedly got %q", input, name)
		}
	}
}

func TestUsagesComeFromSetMetadata(t *testing.T) {
	set := mustSet(t, "//",
		slash.Command{Name: "add", Description: "Add a task.", Run: commandHandler}.WithArgumentUsage("<args>"),
		slash.Command{Name: "review", Run: commandHandler},
		slash.Command{Name: "test", Run: commandHandler}.WithArguments("quick", "all"),
	)
	want := []string{"//add <args>", "//review", "//test {all|quick}"}
	if got := set.ListUsages(); !slices.Equal(got, want) {
		t.Errorf("got usages %v, want %v", got, want)
	}
	wantHelp := []slash.HelpEntry{
		{Usage: "//add <args>", Description: "Add a task."},
		{Usage: "//review"},
		{Usage: "//test {all|quick}"},
	}
	if got := set.GetHelpEntries(); !slices.Equal(got, wantHelp) {
		t.Errorf("got help entries %#v, want %#v", got, wantHelp)
	}
}

func TestArgumentUsageSummarisesArgumentsThatStillComplete(t *testing.T) {
	command := slash.Command{Name: "open", Run: commandHandler}.
		WithArguments("config-dir", "session-dir").
		WithArgumentUsage("<target>")
	set := mustSet(t, "/", command)
	registry := mustRegistry(t, set)

	want := []string{"/open <target>"}
	if got := set.ListUsages(); !slices.Equal(got, want) {
		t.Errorf("got usages %v, want %v", got, want)
	}

	assertCompletions(t, registry, "/open s", []string{"/open session-dir"})
}

func TestAnInvocationExpandsOnlyWhenItsCommandCan(t *testing.T) {
	expandable := slash.Command{Name: "expand", Run: commandHandler}.
		WithExpansion(func(arguments slash.Arguments) (string, error) {
			return "expanded " + arguments.Text, nil
		})
	invocation := slash.Invocation{Command: &expandable, Arguments: slash.Arguments{Text: "this"}}

	expansion, isExpandable, err := invocation.Expand()
	if err != nil {
		t.Fatal(err)
	}
	if expansion != "expanded this" || !isExpandable {
		t.Errorf("expanded to %q with availability %v", expansion, isExpandable)
	}

	ordinary := slash.Command{Name: "ordinary", Run: commandHandler}
	for name, invocation := range map[string]slash.Invocation{
		"ordinary command": {Command: &ordinary},
		"empty invocation": {},
	} {
		expansion, isExpandable, err = invocation.Expand()
		if expansion != "" || isExpandable || err != nil {
			t.Errorf("%s expanded to %q with availability %v and error %v", name, expansion, isExpandable, err)
		}
	}
}

func TestUsageErrorIsRecognised(t *testing.T) {
	err := slash.BuildUsageError()
	if !slash.IsUsageError(err) {
		t.Errorf("got %T %q", err, err)
	}
}

func TestCommandErrorsAreFormattedForFeedback(t *testing.T) {
	invocation := slash.Invocation{Name: "/copy", Usage: "/copy {session-dir|session-id|session-name}"}
	if got := slash.FormatError(invocation, slash.BuildUsageError()); got != "Usage: /copy {session-dir|session-id|session-name}" {
		t.Errorf("got usage error %q", got)
	}
	invocation = slash.Invocation{Name: "/conf", Usage: "/conf"}
	if got := slash.FormatError(invocation, errors.New("editor is not configured")); got != "/conf: Editor is not configured" {
		t.Errorf("got operational error %q", got)
	}
}

func mustSet(t *testing.T, prefix string, commands ...slash.Command) slash.CommandSet {
	t.Helper()

	set, err := slash.NewCommandSet(prefix, commands...)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func mustRegistry(t *testing.T, sets ...slash.CommandSet) slash.Registry {
	t.Helper()

	registry, err := slash.NewRegistry(sets...)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func TestUsageErrorsCanBeWrapped(t *testing.T) {
	if !slash.IsUsageError(errors.Join(errors.New("wrapper"), slash.BuildUsageError())) {
		t.Error("expected wrapped usage error to be recognised")
	}
}

func TestOperationalErrorCapitalisesItsFirstRune(t *testing.T) {
	invocation := slash.Invocation{Name: "/open"}
	if got := slash.FormatError(invocation, errors.New("über failure")); !strings.HasPrefix(got, "/open: Über") {
		t.Errorf("got %q", got)
	}
}

func TestNothingCompletesWhereNoArgumentMatches(t *testing.T) {
	registry := mustRegistry(t, mustSet(t, "/",
		slash.Command{Name: "copy", Run: commandHandler}.WithArguments("session-name"),
		slash.Command{Name: "revoke", Run: commandHandler}.WithListedArguments(func() []string { return nil }),
	))

	for _, prefix := range []string{"/copy x", "/revoke ", "/revoke /tmp"} {
		if registry.Completes(prefix) {
			t.Errorf("Completes(%q) unexpectedly held", prefix)
		}
	}

	for _, completion := range registry.ListCompletions("/") {
		if completion.Text == "/revoke" && completion.TakesArguments {
			t.Error("a command listing no arguments claimed to take them")
		}
	}
}

func TestListedChoicesKeepTheirDetailsAndFilterOnlyOnText(t *testing.T) {
	values := []slash.ArgumentChoice{
		{Text: "second", Detail: "first in the list"},
		{Text: "first", Detail: "a description"},
		{Text: "third"},
	}
	registry := mustRegistry(t, mustSet(t, "/",
		slash.Command{Name: "pick", Run: commandHandler}.
			WithListedChoices(func() []slash.ArgumentChoice { return values }).WithManyArguments(),
	))
	invocation, ok := registry.Find("/pick")
	if !ok || invocation.Usage != "/pick {first|second|third}" {
		t.Fatalf("unexpected usage %q", invocation.Usage)
	}
	want := []slash.Completion{{Text: "/pick first", Label: "first", Description: "a description"}}
	if got := registry.ListCompletions("/pick f"); !slices.Equal(got, want) {
		t.Fatalf("filtering matched a description or lost one: %+v", got)
	}
	values[0].Detail = "changed"
	want = []slash.Completion{
		{Text: "/pick first second", Label: "second", Description: "changed"},
		{Text: "/pick first third", Label: "third"},
	}
	if got := registry.ListCompletions("/pick first "); !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if values[0].Text != "second" || len(values) != 3 {
		t.Fatalf("completion modified the source: %+v", values)
	}
}
