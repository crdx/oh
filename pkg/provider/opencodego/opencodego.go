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
	"crdx.org/oh/pkg/wire/google/generatecontent"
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
	versionSuffix     = "/v1"
	googleBase        = "/google/v1beta"
)

type conversation interface {
	agent.Provider
	agent.State
	SystemPrompt() string
	Models(ctx context.Context) ([]agent.Model, error)
	ObserveHTTP(observer req.Observer)
	IdleAfter(after time.Duration)
	TakeStreamTimeoutsFrom(source func() req.StreamTimeouts)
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
	case agent.GenerateContentWire:
		return newGenerateContentClient(url, token, model, effort, maxOutputTokens)
	}

	return nil, fmt.Errorf("chat: no wire protocol is known for %s: run with -u to update the model list", model)
}

func Speaks(wire agent.Wire) bool {
	switch wire {
	case agent.ResponsesWire, agent.MessagesWire, agent.CompletionsWire, agent.GenerateContentWire:
		return true
	default:
		return false
	}
}

func newCompletionsClient(url string, token string, model string, effort string, maxOutputTokens int) (*Client, error) {
	conversation, err := chatcompletions.New(url, requestHeaders(token), model, effort, maxOutputTokens)
	if err != nil {
		return nil, err
	}

	return &Client{conversation: conversation, Token: token, toolsText: chatcompletions.ToolsText}, nil
}

func newResponsesClient(url string, token string, model string, effort string, maxOutputTokens int) (*Client, error) {
	conversation, err := responses.NewAt(
		besideCompletions(url, responsesSuffix),
		requestHeaders(token),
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
		toolsText:    responses.ToolsText,
	}, nil
}

func newMessagesClient(url string, token string, model string, effort string, maxOutputTokens int) (*Client, error) {
	conversation, err := messages.NewAt(
		besideCompletions(url, messagesSuffix),
		messagesHeaders(token),
		model,
		effort,
		maxOutputTokens,
	)
	if err != nil {
		return nil, err
	}

	return &Client{conversation: conversation, Token: token, toolsText: messages.ToolsText}, nil
}

func newGenerateContentClient(url string, token string, model string, effort string, maxOutputTokens int) (*Client, error) {
	conversation, err := generatecontent.New(
		googleAddress(url),
		googleHeaders(token),
		model,
		effort,
		maxOutputTokens,
	)
	if err != nil {
		return nil, err
	}

	return &Client{conversation: conversation, Token: token, toolsText: generatecontent.ToolsText}, nil
}

func besideCompletions(completionsAddress string, suffix string) string {
	return strings.TrimSuffix(completionsAddress, completionsSuffix) + suffix
}

func googleAddress(completionsAddress string) string {
	return strings.TrimSuffix(strings.TrimSuffix(completionsAddress, completionsSuffix), versionSuffix) + googleBase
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

func (self *Client) ToolsText(tools []tool.Tool) string {
	return self.toolsText(tools)
}

func (self *Client) observedRequests() *req.Client {
	client := req.New(asideTimeout)
	if self.observer != nil {
		client.Observe(self.observer)
	}

	return client
}

func (self *Client) headers() http.Header {
	return requestHeaders(self.Token)
}

func requestHeaders(token string) http.Header {
	return identifiedHeaders("Authorization", "Bearer "+token)
}

func messagesHeaders(token string) http.Header {
	return identifiedHeaders("X-Api-Key", token)
}

func googleHeaders(token string) http.Header {
	return identifiedHeaders("X-Goog-Api-Key", token)
}

func identifiedHeaders(keyName string, keyValue string) http.Header {
	header := http.Header{}
	header.Set(keyName, keyValue)
	header.Set("User-Agent", useragent.Get())
	return header
}
