package lookup

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/internal/stop"
	"crdx.org/oh/pkg/tool"
)

type searchStub struct {
	query        string
	queries      int
	output       string
	err          error
	beforeReturn func()
}

func (self *searchStub) Search(_ context.Context, query string) (string, error) {
	self.query = query
	self.queries++
	if self.beforeReturn != nil {
		self.beforeReturn()
	}

	return self.output, self.err
}

func allowLookup(context.Context, string, string) error { return nil }

func TestACancelledLookupStopsBeforeItSearches(t *testing.T) {
	searcher := &searchStub{output: "cited answer"}
	call, err := New(func() bool { return true }, allowLookup, searcher).Parse(`{"query":"weather","intent":"Checking the weather for today"}`)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(stop.Because("user pressed escape"))

	_, err = call.Exec(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want a cancellation", err)
	}
	if want := "The tool call did not run (user pressed escape)"; err.Error() != want {
		t.Errorf("got %q, want %q", err, want)
	}
	if searcher.queries != 0 {
		t.Errorf("searched %d times after cancellation", searcher.queries)
	}
}

func TestACancelledLookupKeepsPartialOutput(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	searcher := &searchStub{
		output:       "partial answer",
		err:          context.Canceled,
		beforeReturn: func() { cancel(stop.Because("user pressed escape")) },
	}
	call, err := New(func() bool { return true }, allowLookup, searcher).Parse(`{"query":"weather","intent":"Checking the weather for today"}`)
	if err != nil {
		t.Fatal(err)
	}

	result, err := call.Exec(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want a cancellation", err)
	}
	if !strings.Contains(result.Output, "partial answer") {
		t.Errorf("lost partial output: %q", result.Output)
	}
	wantNote := "note: The search stopped (user pressed escape)."
	if !strings.Contains(result.Output, wantNote) {
		t.Errorf("got %q, want %q", result.Output, wantNote)
	}
}

func TestLookupDelegatesToTheConfiguredSearcher(t *testing.T) {
	searcher := &searchStub{output: "cited answer"}
	call, err := New(func() bool { return true }, allowLookup, searcher).Parse(`{"query":"current weather","intent":"Checking the weather for today"}`)
	if err != nil {
		t.Fatal(err)
	}

	result, err := call.Exec(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if searcher.query != "current weather" || result.Output != tool.MarkUntrusted(`a web search for "current weather"`, "cited answer") {
		t.Errorf("got query %q and output %q", searcher.query, result.Output)
	}
}

func TestLookupReportsTheSearchersFailure(t *testing.T) {
	failure := errors.New("search failed")
	call, err := New(func() bool { return true }, allowLookup, &searchStub{err: failure}).Parse(`{"query":"weather","intent":"Checking the weather for today"}`)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := call.Exec(t.Context()); !errors.Is(err, failure) {
		t.Errorf("got %v", err)
	}
}

func TestLookupRejectsAnEmptyQuery(t *testing.T) {
	if _, err := New(func() bool { return true }, allowLookup, &searchStub{}).Parse(`{"query":"  ","intent":"Checking the weather for today"}`); err == nil {
		t.Error("expected an empty query to be rejected")
	}
}

func TestLookupIsAConcurrentTool(t *testing.T) {
	offeredTool := New(func() bool { return true }, allowLookup, &searchStub{})

	if offeredTool.GetName() != "lookup" {
		t.Errorf("got name %q", offeredTool.GetName())
	}
	if !offeredTool.IsConcurrent() {
		t.Error("expected the tool to be concurrent")
	}
}

func TestLookupIsRefusedWithoutLookupAccess(t *testing.T) {
	searcher := &searchStub{output: "cited answer"}

	call, err := New(func() bool { return false }, allowLookup, searcher).Parse(`{"query":"weather","intent":"Checking the weather for today"}`)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := call.Exec(t.Context()); !errors.Is(err, ErrWithheld) {
		t.Errorf("got %v, want %v", err, ErrWithheld)
	}
	if searcher.query != "" {
		t.Errorf("the searcher was reached with %q", searcher.query)
	}
}

func TestLookupReportsAnAnswerWithNoContent(t *testing.T) {
	call, err := New(func() bool { return true }, allowLookup, &searchStub{}).Parse(`{"query":"weather","intent":"Checking the weather for today"}`)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := call.Exec(t.Context()); err == nil || !strings.Contains(err.Error(), "no content") {
		t.Errorf("got %v", err)
	}
}

func TestARefusedLookupSearchesForNothing(t *testing.T) {
	searcher := &searchStub{output: "cited answer"}
	refusal := errors.New("the user refused this lookup")

	call, err := New(
		func() bool { return true },
		func(context.Context, string, string) error { return refusal },
		searcher,
	).Parse(`{"query":"weather","intent":"Checking the weather for today"}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err := call.Exec(t.Context()); !errors.Is(err, refusal) {
		t.Errorf("got %v, want the refusal", err)
	}
	if searcher.queries != 0 {
		t.Errorf("the searcher was asked %d times", searcher.queries)
	}
}

func TestALookupIsAskedAboutTheQueryAndIntentItWasGiven(t *testing.T) {
	var asked []string

	call, err := New(
		func() bool { return true },
		func(_ context.Context, query string, intent string) error {
			asked = append(asked, query, intent)
			return nil
		},
		&searchStub{output: "cited answer"},
	).Parse(`{"query":"current weather","intent":"checking the weather for today"}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, err := call.Exec(t.Context()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if want := []string{"current weather", "Checking the weather for today"}; !slices.Equal(asked, want) {
		t.Errorf("got approval for %q, want %q", asked, want)
	}
}

func TestALookupWithoutAnIntentIsRefused(t *testing.T) {
	_, err := New(func() bool { return true }, allowLookup, &searchStub{}).Parse(`{"query":"weather"}`)

	if err == nil || err.Error() != "intent is required" {
		t.Fatalf("got %v, want the required-intent error", err)
	}
}

func TestALookupMadeBeforeItTookAnIntentStillParses(t *testing.T) {
	current := New(func() bool { return true }, allowLookup, &searchStub{})
	frozen := tool.WithSnapshot(current, tool.Snapshot{
		Definition: tool.Definition{
			Name:        current.GetName(),
			Description: current.GetDescription(),
			Schema:      tool.Schema{tool.DeclareString("query", "web lookup query")},
		},
		Revision: current.GetRevision(),
	})

	call, err := frozen.Parse(`{"query":"weather"}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rendering := call.GetRendering(); rendering.Subject != "weather" || rendering.Intent != "" {
		t.Errorf("got rendering %#v, want the query alone", rendering)
	}
}

func TestTheIntentOfALookupReachesItsCallRow(t *testing.T) {
	call, err := New(func() bool { return true }, allowLookup, &searchStub{}).
		Parse(`{"query":"weather","intent":"checking the weather for today"}`)
	if err != nil {
		t.Fatal(err)
	}

	rendering := call.GetRendering()
	if rendering.Intent != "Checking the weather for today" || rendering.Subject != "weather" || rendering.Kind != Name {
		t.Errorf("got rendering %#v, want the spoken intent ahead of the query", rendering)
	}
}

func TestALookupStartsInTheBackground(t *testing.T) {
	if !tool.StartsInBackground(New(func() bool { return true }, allowLookup, &searchStub{})) {
		t.Error("a lookup holds the turn")
	}
}
