package opencodego

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"crdx.org/oh/internal/req"
	"crdx.org/oh/internal/useragent"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/wire/anthropic/messages"
	"crdx.org/oh/pkg/wire/openai/chatcompletions"
	"crdx.org/oh/pkg/wire/openai/responses"
)

const (
	asideTimeout  = 30 * time.Second
	outputCeiling = 32_000
	sessionHeader = "X-Opencode-Session"

	completionsSuffix = "/chat/completions"
	responsesSuffix   = "/responses"
	messagesSuffix    = "/messages"
)

type conversation interface {
	agent.Provider
	agent.State
	GetSystemPrompt() string
	ListModels(ctx context.Context) ([]agent.Model, error)
	ObserveHTTP(observer req.Observer)
	SetIdleTimeout(after time.Duration)
	TakeStreamTimeouts(timeouts req.StreamTimeouts)
	SetRequestHeader(name string, value string)
}

type Client struct {
	conversation

	UsageURL string
	Token    string

	responses *responses.Client
	toolsText func([]tool.Tool) string
	observer  req.Observer
}

func New(
	url string,
	token string,
	model string,
	wire agent.Wire,
	effort string,
	maxOutputTokens int,
) (*Client, error) {
	for _, setting := range []struct {
		name  string
		value string
	}{
		{"URL", url},
		{"Model", model},
		{"Token", token},
	} {
		if setting.value == "" {
			return nil, fmt.Errorf("chat: %s is empty", setting.name)
		}
	}

	if maxOutputTokens > 0 {
		maxOutputTokens = min(maxOutputTokens, outputCeiling)
	}

	switch wire {
	case agent.ResponsesWire:
		return newResponsesClient(url, token, model, effort, maxOutputTokens)
	case agent.MessagesWire:
		return newMessagesClient(url, token, model, effort, maxOutputTokens)
	case agent.CompletionsWire:
		return newCompletionsClient(url, token, model, effort, maxOutputTokens)
	}

	return nil, fmt.Errorf("chat: no wire protocol is known for %s: run with -u to update the model list", model)
}

func Speaks(wire agent.Wire) bool {
	switch wire {
	case agent.ResponsesWire, agent.MessagesWire, agent.CompletionsWire:
		return true
	default:
		return false
	}
}

func newCompletionsClient(url string, token string, model string, effort string, maxOutputTokens int) (*Client, error) {
	conversation, err := chatcompletions.New(url, buildRequestHeaders(token), model, effort, maxOutputTokens)
	if err != nil {
		return nil, err
	}

	return &Client{conversation: conversation, Token: token, toolsText: chatcompletions.FormatTools}, nil
}

func newResponsesClient(url string, token string, model string, effort string, maxOutputTokens int) (*Client, error) {
	conversation, err := responses.NewAt(
		besideCompletions(url, responsesSuffix),
		buildRequestHeaders(token),
		model,
		effort,
		maxOutputTokens,
	)
	if err != nil {
		return nil, err
	}

	return &Client{
		conversation: conversation,
		Token:        token,
		responses:    conversation,
		toolsText:    responses.FormatTools,
	}, nil
}

func newMessagesClient(url string, token string, model string, effort string, maxOutputTokens int) (*Client, error) {
	conversation, err := messages.NewAt(
		besideCompletions(url, messagesSuffix),
		buildMessagesHeaders(token),
		model,
		effort,
		maxOutputTokens,
	)
	if err != nil {
		return nil, err
	}

	return &Client{conversation: conversation, Token: token, toolsText: messages.FormatTools}, nil
}

func besideCompletions(completionsAddress string, suffix string) string {
	return strings.TrimSuffix(completionsAddress, completionsSuffix) + suffix
}

func (self *Client) UseSession(id string) {
	self.SetRequestHeader(sessionHeader, id)
	if self.responses != nil {
		self.responses.UseSession(id)
	}
}

func (self *Client) ObserveHTTP(observer req.Observer) {
	self.observer = observer
	self.conversation.ObserveHTTP(observer)
}

func (self *Client) FormatTools(tools []tool.Tool) string {
	return self.toolsText(tools)
}

func (self *Client) buildObservedRequests() *req.Client {
	return req.NewObserved(asideTimeout, self.observer)
}

func (self *Client) buildHeaders() http.Header {
	return buildRequestHeaders(self.Token)
}

func buildRequestHeaders(token string) http.Header {
	return buildIdentifiedHeaders("Authorization", "Bearer "+token)
}

func buildMessagesHeaders(token string) http.Header {
	return buildIdentifiedHeaders("X-Api-Key", token)
}

func buildIdentifiedHeaders(keyName string, keyValue string) http.Header {
	header := http.Header{}
	header.Set(keyName, keyValue)
	header.Set("User-Agent", useragent.Get())
	return header
}
