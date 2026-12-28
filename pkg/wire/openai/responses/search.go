package responses

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"crdx.org/oh/internal/req"
	"crdx.org/oh/internal/sse"
	"crdx.org/oh/internal/useragent"
	"crdx.org/oh/internal/util"
)

const (
	searchHeaderTimeout = 2 * time.Minute
	searchIdleTimeout   = 2 * time.Minute
	searchModelLifetime = 5 * time.Minute
	searchInstructions  = "Search the web for current, reliable information. Answer directly and cite sources with Markdown links."
)

const SearchEffort = "high"

const avoidedSearchFamily = "astra"

type SearchClient struct {
	URL string

	tokens   TokenSource
	session  string
	requests *req.Client
	observer req.Observer
	now      func() time.Time

	modelGate     chan struct{}
	model         string
	modelChosenAt time.Time
}

func NewSearch(tokens TokenSource) *SearchClient {
	client := &SearchClient{
		URL:       Endpoint,
		tokens:    tokens,
		session:   util.NewToken(),
		requests:  req.NewStreaming(searchHeaderTimeout, searchIdleTimeout),
		now:       time.Now,
		modelGate: make(chan struct{}, 1),
	}

	client.requests.CompressWith(req.Zstd)

	return client
}

func (self *SearchClient) SetIdleTimeout(after time.Duration) {
	self.requests.SetIdleTimeout(after)
}

func (self *SearchClient) TakeTimeFrom(clock func() time.Time) {
	self.now = clock
}

func (self *SearchClient) ObserveHTTP(observer req.Observer) {
	self.observer = observer
	self.requests.Observe(observer)
	if source, ok := self.tokens.(observedTokenSource); ok {
		source.ObserveHTTP(observer)
	}
}

func (self *SearchClient) Search(ctx context.Context, query string) (string, error) {
	token, err := self.tokens.GetToken()
	if err != nil {
		return "", err
	}

	model, err := self.chooseModel(ctx, token)
	if err != nil {
		return "", fmt.Errorf("could not choose a web search model: %w", err)
	}

	stream, _, err := self.requests.Stream(ctx, self.URL, searchRequest{
		Model:        model,
		Instructions: searchInstructions,
		Input:        []userMessage{{Role: "user", Content: query}},
		Store:        false,
		Stream:       true,
		Reasoning:    reasoning{Effort: SearchEffort, Summary: Summary},
		Tools: []searchTool{{
			Type:              "web_search",
			SearchContextSize: "high",
		}},
	}, self.buildHeaders(token, model))
	if err != nil {
		return "", fmt.Errorf("web search failed: %w", err)
	}
	defer func() { _ = stream.Close() }()

	return readSearchReply(stream)
}

func (self *SearchClient) chooseModel(ctx context.Context, token Token) (string, error) {
	select {
	case self.modelGate <- struct{}{}:
		defer func() { <-self.modelGate }()
	case <-ctx.Done():
		return "", ctx.Err()
	}

	now := util.StripMonotonic(self.now())
	age := now.Sub(self.modelChosenAt)
	if self.model != "" && age >= 0 && age < searchModelLifetime {
		return self.model, nil
	}

	address, isListable := resolveModelsAddress(self.URL)
	if !isListable {
		return "", errors.New("the endpoint has no model list")
	}

	listing, err := fetchCatalogue(
		ctx,
		req.NewObserved(asideTimeout, self.observer),
		address,
		buildRequestHeaders(token, self.session),
	)
	if err != nil {
		return "", err
	}

	model, isFound := listing.findBestModel(SearchEffort, avoidedSearchFamily)
	if !isFound {
		return "", errors.New("the endpoint lists no usable model")
	}

	self.model = model
	self.modelChosenAt = now

	return model, nil
}

func (self *SearchClient) buildHeaders(token Token, model string) http.Header {
	header := buildRequestHeaders(token, self.session)
	header.Set(routingHintHeader, formatRoutingHint(model, ""))

	return header
}

type searchRequest struct {
	Model        string        `json:"model"`
	Instructions string        `json:"instructions"`
	Input        []userMessage `json:"input"`
	Store        bool          `json:"store"`
	Stream       bool          `json:"stream"`
	Reasoning    reasoning     `json:"reasoning"`
	Tools        []searchTool  `json:"tools"`
}

type searchTool struct {
	Type              string `json:"type"`
	SearchContextSize string `json:"search_context_size"`
}

type searchEvent struct {
	Type     string            `json:"type"`
	Delta    string            `json:"delta"`
	Error    *searchEventError `json:"error"`
	Response *struct {
		Error *searchEventError `json:"error"`
	} `json:"response"`
}

type searchEventError struct {
	Message string `json:"message"`
}

func readSearchReply(reader io.Reader) (string, error) {
	var output strings.Builder

	err := sse.Read(reader, func(payload string) (bool, error) {
		if payload == "[DONE]" {
			return true, nil
		}

		var event searchEvent
		if err := json.Unmarshal([]byte(payload), &event); err != nil {
			return false, fmt.Errorf("could not parse the web search response: %w", err)
		}

		if event.Type == "response.output_text.delta" {
			_, _ = output.WriteString(event.Delta)
		}
		if event.Error != nil && event.Error.Message != "" {
			return false, errors.New(event.Error.Message)
		}
		if event.Response != nil && event.Response.Error != nil && event.Response.Error.Message != "" {
			return false, errors.New(event.Response.Error.Message)
		}

		return event.Type == "response.completed", nil
	})
	if err != nil {
		return output.String(), fmt.Errorf("could not read the web search response: %w", err)
	}
	if output.Len() == 0 {
		return "", errors.New("web search returned no answer")
	}

	return output.String(), nil
}

func formatRoutingHint(model string, serviceTier string) string {
	if serviceTier == "" {
		return "model=" + model
	}

	return "model=" + model + ";tier=" + serviceTier
}

func buildRequestHeaders(token Token, session string) http.Header {
	header := http.Header{}

	header.Set("Authorization", "Bearer "+token.Access)
	header.Set("Chatgpt-Account-Id", token.AccountID)
	header.Set("Originator", Originator)
	header.Set("Openai-Beta", "responses=experimental")
	header.Set("Accept", "text/event-stream")
	header.Set("Session-Id", session)
	header.Set("User-Agent", useragent.Get())

	return header
}
