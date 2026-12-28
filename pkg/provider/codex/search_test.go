package codex_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"crdx.org/oh/internal/req"
	"crdx.org/oh/pkg/provider/codex"
)

const (
	searchModel  = "best"
	searchModels = `{"models":[{"slug":"best","visibility":"list","priority":1,"supported_reasoning_levels":[{"effort":"high"}]}]}`

	searchPath       = "/backend-api/codex/responses"
	searchModelsPath = "/backend-api/codex/models"
)

func withModels(search http.HandlerFunc) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == searchModelsPath {
			writer.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(writer, searchModels)

			return
		}

		search(writer, request)
	}
}

func newSearch(server *httptest.Server) *codex.SearchClient {
	client := codex.NewSearch(codex.BuildStatic("token", "account"))
	client.URL = server.URL + searchPath

	return client
}

func TestSearchUsesTheCodexBackendAndAuthHeaders(t *testing.T) {
	var requestBody []byte
	var requestHeader http.Header
	server := httptest.NewServer(withModels(func(writer http.ResponseWriter, request *http.Request) {
		requestBody, _ = io.ReadAll(request.Body)
		requestHeader = request.Header.Clone()
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(writer, events(answer("sun"), answer("ny"), completed))
	}))
	defer server.Close()

	client := newSearch(server)

	output, err := client.Search(t.Context(), "current weather")
	if err != nil {
		t.Fatal(err)
	}
	if output != "sunny" {
		t.Errorf("got %q", output)
	}

	for name, want := range map[string]string{
		"Authorization":        "Bearer token",
		"Chatgpt-Account-Id":   "account",
		"Originator":           codex.Originator,
		"Openai-Beta":          "responses=experimental",
		"X-Codex-Routing-Hint": "model=" + searchModel,
		"User-Agent":           fmt.Sprintf("oh (%s; %s)", runtime.GOOS, runtime.GOARCH),
	} {
		if got := requestHeader.Get(name); got != want {
			t.Errorf("%s is %q, want %q", name, got, want)
		}
	}
	if requestHeader.Get("Session-Id") == "" {
		t.Error("search request has no session ID")
	}

	var body struct {
		Model        string `json:"model"`
		Instructions string `json:"instructions"`
		Input        []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"input"`
		Store     bool `json:"store"`
		Stream    bool `json:"stream"`
		Reasoning struct {
			Effort string `json:"effort"`
		} `json:"reasoning"`
		Tools []struct {
			Type              string `json:"type"`
			SearchContextSize string `json:"search_context_size"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(requestBody, &body); err != nil {
		t.Fatal(err)
	}
	if body.Model != searchModel || !body.Stream || body.Store {
		t.Errorf("unexpected request: %#v", body)
	}
	if len(body.Input) != 1 || body.Input[0].Role != "user" || body.Input[0].Content != "current weather" {
		t.Errorf("expected the query as a list of one user message, got %#v", body.Input)
	}
	if body.Instructions == "" {
		t.Error("search request has no instructions")
	}
	if body.Reasoning.Effort != codex.SearchEffort {
		t.Errorf("expected the effort to be stated as %q, got %q", codex.SearchEffort, body.Reasoning.Effort)
	}
	if len(body.Tools) != 1 || body.Tools[0].Type != "web_search" || body.Tools[0].SearchContextSize != "high" {
		t.Errorf("unexpected search tools: %#v", body.Tools)
	}
}

func TestSearchReportsStreamFailures(t *testing.T) {
	server := httptest.NewServer(withModels(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(writer, events(answer("partial answer"), `{"type":"error","error":{"message":"quota gone"}}`))
	}))
	defer server.Close()

	client := newSearch(server)

	output, err := client.Search(t.Context(), "weather")
	if err == nil || !strings.Contains(err.Error(), "quota gone") {
		t.Errorf("got %v", err)
	}
	if output != "partial answer" {
		t.Errorf("got %q, want the partial answer", output)
	}
}

func TestSearchOutlastsASlowButTalkativeAnswer(t *testing.T) {
	const idleAfter = 200 * time.Millisecond

	server := httptest.NewServer(withModels(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")

		for _, word := range []string{"a ", "slow ", "but ", "steady ", "answer"} {
			_, _ = fmt.Fprint(writer, events(answer(word)))
			_ = http.NewResponseController(writer).Flush()
			time.Sleep(idleAfter / 4)
		}

		_, _ = fmt.Fprint(writer, events(completed))
	}))
	defer server.Close()

	client := newSearch(server)
	client.SetIdleTimeout(idleAfter)

	output, err := client.Search(t.Context(), "weather")
	if err != nil {
		t.Fatal(err)
	}
	if output != "a slow but steady answer" {
		t.Errorf("got %q", output)
	}
}

func TestSearchEndsAnAnswerThatGoesQuiet(t *testing.T) {
	const idleAfter = 100 * time.Millisecond

	server := httptest.NewServer(withModels(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(writer, events(answer("thinking")))
		_ = http.NewResponseController(writer).Flush()

		select {
		case <-time.After(10 * idleAfter):
		case <-request.Context().Done():
		}
	}))
	defer server.Close()

	client := newSearch(server)
	client.SetIdleTimeout(idleAfter)

	_, err := client.Search(t.Context(), "weather")

	var wentQuiet *req.IdleError
	if !errors.As(err, &wentQuiet) {
		t.Fatalf("got %v", err)
	}
	if wentQuiet.After != idleAfter {
		t.Errorf("the stream reported %s of silence, want %s", wentQuiet.After, idleAfter)
	}
}

type searchEndpoint struct {
	*httptest.Server

	mutex       sync.Mutex
	document    string
	listedCount int
	askedModels []string
}

func serveSearches(t *testing.T, document string) *searchEndpoint {
	t.Helper()

	endpoint := &searchEndpoint{document: document}
	endpoint.Server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		endpoint.mutex.Lock()
		defer endpoint.mutex.Unlock()

		if request.URL.Path == searchModelsPath {
			endpoint.listedCount++
			writer.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(writer, endpoint.document)

			return
		}

		var body struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		endpoint.askedModels = append(endpoint.askedModels, body.Model)
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(writer, events(answer("found"), completed))
	}))
	t.Cleanup(endpoint.Close)

	return endpoint
}

func (self *searchEndpoint) offer(document string) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	self.document = document
}

func TestSearchAsksTheBestModelOutsideTheAstraFamily(t *testing.T) {
	const high = `"supported_reasoning_levels":[{"effort":"high"}]`

	for name, document := range map[string]string{
		"the best comes last": `{"models":[
			{"slug":"worse","visibility":"list","priority":4,` + high + `},
			{"slug":"best","visibility":"list","priority":2,` + high + `}]}`,
		"a better one is hidden": `{"models":[
			{"slug":"hidden","visibility":"hide","priority":1,` + high + `},
			{"slug":"best","visibility":"list","priority":2,` + high + `}]}`,
		"a better one is an astra": `{"models":[
			{"slug":"gpt-6.3-astra","visibility":"list","priority":1,` + high + `},
			{"slug":"best","visibility":"list","priority":2,` + high + `}]}`,
		"a better one lacks the effort": `{"models":[
			{"slug":"shallow","visibility":"list","priority":1,"supported_reasoning_levels":[{"effort":"low"}]},
			{"slug":"best","visibility":"list","priority":2,` + high + `}]}`,
		"the efforts are unknown": `{"models":[{"slug":"best","visibility":"list","priority":1}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			endpoint := serveSearches(t, document)

			if _, err := newSearch(endpoint.Server).Search(t.Context(), "weather"); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(endpoint.askedModels, []string{"best"}) {
				t.Errorf("search asked %q, want the best model", endpoint.askedModels)
			}
		})
	}
}

func TestSearchesMadeTogetherShareOneModelList(t *testing.T) {
	const searchCount = 5

	endpoint := serveSearches(t, searchModels)
	client := newSearch(endpoint.Server)

	var group sync.WaitGroup
	for range searchCount {
		group.Go(func() {
			if _, err := client.Search(t.Context(), "weather"); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()

	if endpoint.listedCount != 1 || len(endpoint.askedModels) != searchCount {
		t.Errorf("%d searches read the model list %d times, want once", len(endpoint.askedModels), endpoint.listedCount)
	}
}

func TestSearchLeavesAModelTheAccountLoses(t *testing.T) {
	const replacement = `{"models":[{"slug":"replacement","visibility":"list","priority":1}]}`

	endpoint := serveSearches(t, searchModels)
	client := newSearch(endpoint.Server)
	now := time.Date(2026, time.December, 28, 12, 0, 0, 0, time.UTC)
	client.TakeTimeFrom(func() time.Time { return now })

	search := func() {
		t.Helper()
		if _, err := client.Search(t.Context(), "weather"); err != nil {
			t.Fatal(err)
		}
	}

	search()
	endpoint.offer(replacement)
	now = now.Add(5*time.Minute - time.Second)
	search()
	now = now.Add(time.Second)
	search()
	endpoint.offer(searchModels)
	now = now.Add(-time.Hour)
	search()

	if want := []string{"best", "best", "replacement", "best"}; !slices.Equal(endpoint.askedModels, want) {
		t.Errorf("search asked %q, want %q", endpoint.askedModels, want)
	}
}

func TestSearchSaysWhyItHasNoModel(t *testing.T) {
	for name, test := range map[string]struct {
		document string
		path     string
		want     string
	}{
		"nothing usable": {
			document: `{"models":[{"slug":"hidden","visibility":"hide","priority":1}]}`,
			path:     searchPath,
			want:     "could not choose a web search model: the endpoint lists no usable model",
		},
		"only an astra": {
			document: `{"models":[{"slug":"gpt-6.3-astra","visibility":"list","priority":1}]}`,
			path:     searchPath,
			want:     "could not choose a web search model: the endpoint lists no usable model",
		},
		"no list": {
			path: "/v1/messages",
			want: "could not choose a web search model: the endpoint has no model list",
		},
		"an unreadable list": {
			document: `not json`,
			path:     searchPath,
			want:     "could not choose a web search model: parse the response",
		},
	} {
		t.Run(name, func(t *testing.T) {
			endpoint := serveSearches(t, test.document)
			client := newSearch(endpoint.Server)
			client.URL = endpoint.URL + test.path

			_, err := client.Search(t.Context(), "weather")
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("got %v, want %q", err, test.want)
			}
			if len(endpoint.askedModels) != 0 {
				t.Errorf("a search went out to %q", endpoint.askedModels)
			}
		})
	}
}

func TestAStoppedSearchDoesNotWaitForTheModelList(t *testing.T) {
	isListing := make(chan struct{})
	canList := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == searchModelsPath {
			close(isListing)
			<-canList
			_, _ = fmt.Fprint(writer, searchModels)

			return
		}

		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(writer, events(answer("found"), completed))
	}))
	defer server.Close()

	client := newSearch(server)

	var group sync.WaitGroup
	group.Go(func() {
		if _, err := client.Search(t.Context(), "first"); err != nil {
			t.Error(err)
		}
	})
	<-isListing

	stopped, stop := context.WithCancel(t.Context())
	stop()
	if _, err := client.Search(stopped, "second"); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want the stop", err)
	}

	close(canList)
	group.Wait()
}
