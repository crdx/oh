package messages

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"crdx.org/oh/internal/prefixwatch"
	"crdx.org/oh/internal/req"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/wire/anthropic/thread"
	"crdx.org/oh/pkg/wire/internal/imagehistory"
)

const (
	Endpoint = "https://api.anthropic.com/v1/messages"

	Version = "2023-06-01"

	Beta = "claude-code-20250219,oauth-2025-04-20,fine-grained-tool-streaming-2025-05-14"

	UserAgent = "claude-cli/2.1.290"

	Identity = "You are Claude Code, Anthropic's official CLI for Claude."
)

var Efforts = []string{"low", "medium", "high", "xhigh", "max"}

const (
	asideTimeout              = 30 * time.Second
	hourCacheTTL              = "1h"
	hourCacheBeta             = "extended-cache-ttl-2025-04-11"
	toolInputCorrectionFormat = "Your previous response could not be used because the %q tool call did not contain a JSON object. Try again with a JSON object for its input."
)

type TokenSource interface {
	GetToken() (string, error)
}

type observedTokenSource interface {
	ObserveHTTP(observer req.Observer)
}

type Client struct {
	URL             string
	Model           string
	Effort          string
	MaxOutputTokens int

	tokens           TokenSource
	headerSource     func(token string) http.Header
	extraHeader      http.Header
	identity         string
	thinking         *thinking
	isEffortRequired bool
	instructions     string
	cacheTTL         string
	tools            []functionTool
	toolNames        []string
	history          []json.RawMessage
	requestHistory   imagehistory.Cache[imagehistory.Anthropic]
	prefix           prefixwatch.Watcher
	rewrite          string
	requests         *req.Client
	observer         req.Observer
	thread           thread.Thread
}

func New(tokens TokenSource, model string, effort string, maxOutputTokens int) (*Client, error) {
	client := &Client{
		URL:              Endpoint,
		Model:            model,
		Effort:           effort,
		MaxOutputTokens:  maxOutputTokens,
		tokens:           tokens,
		identity:         Identity,
		thinking:         &thinking{Type: "adaptive", Display: "summarized"},
		isEffortRequired: true,
		requests:         req.NewStreaming(req.DefaultStreamTimeout, req.DefaultStreamTimeout),
		thread:           thread.New(Endpoint),
	}
	client.headerSource = client.buildSubscriptionHeaders
	client.requests.CompressWith(req.Gzip)

	if err := client.checkSettings(); err != nil {
		return nil, err
	}

	return client, nil
}

func NewAt(
	url string,
	requestHeader http.Header,
	model string,
	effort string,
	maxOutputTokens int,
) (*Client, error) {
	fixedHeader := requestHeader.Clone()

	client := &Client{
		URL:             url,
		Model:           model,
		Effort:          effort,
		MaxOutputTokens: maxOutputTokens,
		tokens:          noTokens{},
		requests:        req.NewStreaming(req.DefaultStreamTimeout, req.DefaultStreamTimeout),
		headerSource: func(string) http.Header {
			header := fixedHeader.Clone()
			if header == nil {
				header = http.Header{}
			}
			header.Set("Anthropic-Version", Version)
			header.Set("Accept", "text/event-stream")

			return header
		},
	}

	client.requests.CompressWith(chooseRequestCompression(url))

	if err := client.checkSettings(); err != nil {
		return nil, err
	}

	return client, nil
}

func chooseRequestCompression(address string) req.Compression {
	switch address {
	case Endpoint:
		return req.Gzip
	default:
		return ""
	}
}

type noTokens struct{}

func (self noTokens) GetToken() (string, error) {
	return "", nil
}

func (self *Client) SetRequestHeader(name string, value string) {
	if self.extraHeader == nil {
		self.extraHeader = http.Header{}
	}

	self.extraHeader.Set(name, value)
}

func (self *Client) KeepCacheForAnHour() {
	self.cacheTTL = hourCacheTTL
}

func (self *Client) TakeStreamTimeouts(timeouts req.StreamTimeouts) {
	self.requests.TakeStreamTimeouts(timeouts)
}

func (self *Client) SetIdleTimeout(after time.Duration) {
	self.requests.SetIdleTimeout(after)
}

func (self *Client) ObserveHTTP(observer req.Observer) {
	self.observer = observer
	self.requests.Observe(observer)
	if source, ok := self.tokens.(observedTokenSource); ok {
		source.ObserveHTTP(observer)
	}
}

func (self *Client) Configure(instructions string, tools []tool.Definition) {
	self.instructions = instructions
	self.tools = describe(tools)

	self.toolNames = make([]string, len(tools))
	for i, offer := range tools {
		self.toolNames[i] = offer.Name
	}
}

func (self *Client) GetSystemPrompt() string {
	var parts []string
	for _, block := range self.buildSystem() {
		parts = append(parts, block.Text)
	}
	return strings.Join(parts, "\n\n")
}

func (self *Client) AddUserMessage(text string) {
	self.addUserText(text)
}

func (self *Client) AddToolResults(results []agent.ToolCallResult) {
	blocks := make([]json.RawMessage, 0, len(results))

	for _, result := range results {
		blocks = append(blocks, encodeItem(toolResult{
			Type:      "tool_result",
			ToolUseID: result.ID,
			Content:   encodeToolOutput(result),
			IsError:   result.IsError,
		}))
	}

	self.history = append(self.history, encodeItem(message{Role: userRole, Content: blocks}))
}

func (self *Client) Dump() []json.RawMessage {
	return slices.Clone(self.history)
}

func (self *Client) Load(items []json.RawMessage) {
	self.history = slices.Clone(items)
	self.requestHistory.Reset()
}

func encodeItem(item any) json.RawMessage {
	encodedItem, err := json.Marshal(item)
	if err != nil {
		panic(fmt.Errorf("anthropic: encode history item: %w", err))
	}

	return encodedItem
}

type invalidToolInputError struct {
	toolID    string
	toolName  string
	arguments string
}

func (self invalidToolInputError) Error() string {
	return fmt.Sprintf(callNotJSONObject, self.toolName)
}

func (self invalidToolInputError) GetFaultedCall() agent.ToolCall {
	return agent.ToolCall{ID: self.toolID, Name: self.toolName, Arguments: self.arguments}
}

func (invalidToolInputError) CanRetry() bool {
	return true
}

func (invalidToolInputError) RetryAfter() time.Duration {
	return 0
}

func (invalidToolInputError) IsResumable() bool {
	return true
}

func (self invalidToolInputError) getCorrection() string {
	return fmt.Sprintf(toolInputCorrectionFormat, self.toolName)
}

func (self *Client) Send(ctx context.Context, yield agent.Yield) (agent.Reply, error) {
	self.resumeInterruptedTurn()

	reply, err := self.post(ctx, yield)
	if err == nil {
		err = reply.validateToolInputs()
	}
	if err != nil {
		if prose := reply.buildProse(); prose != nil {
			self.history = append(self.history, prose)
		}
		if invalidInput, ok := errors.AsType[invalidToolInputError](err); ok {
			self.addUserText(invalidInput.getCorrection())
		}

		return agent.Reply{}, err
	}

	if answer := reply.buildMessage(); answer != nil {
		self.history = append(self.history, answer)
	}

	return agent.Reply{
		Calls:         reply.listCalls(self.toolNames),
		Usage:         reply.usage,
		PrefixRewrite: self.rewrite,
	}, nil
}

func (self *Client) buildObservedRequests() *req.Client {
	return req.NewObserved(asideTimeout, self.observer)
}

func (self *Client) checkSettings() error {
	for _, setting := range []struct {
		name  string
		value string
	}{
		{"URL", self.URL},
		{"Model", self.Model},
	} {
		if setting.value == "" {
			return fmt.Errorf("anthropic: %s is empty", setting.name)
		}
	}

	if self.Effort == "" && self.isEffortRequired {
		return errors.New("anthropic: Effort is empty")
	}

	if self.MaxOutputTokens <= 0 {
		return fmt.Errorf("anthropic: MaxOutputTokens is %d, and must be above zero", self.MaxOutputTokens)
	}

	if self.Effort != "" && !slices.Contains(Efforts, self.Effort) {
		return fmt.Errorf(
			"anthropic: Effort is %q, and must be one of: %s",
			self.Effort, strings.Join(Efforts, ", "),
		)
	}

	return nil
}

func (self *Client) post(ctx context.Context, yield agent.Yield) (reply, error) {
	token, err := self.tokens.GetToken()
	if err != nil {
		return reply{}, err
	}

	full := self.buildRequestBody()

	return thread.Send(&self.thread, self.URL, full.buildConversation(), func(attempt thread.Attempt) (reply, thread.Reply, error) {
		header := self.buildHeaders(token)
		attempt.Mark(header)

		answer, err := self.exchange(ctx, full.applyAttempt(attempt), header, yield)
		if err == nil {
			err = answer.validateToolInputs()
		}
		if err != nil {
			return answer, thread.Reply{}, err
		}

		return answer, thread.Reply{ID: answer.id, Answer: answer.buildMessage()}, nil
	})
}

func (self *Client) exchange(ctx context.Context, body request, header http.Header, yield agent.Yield) (reply, error) {
	stream, responseHeader, err := self.requests.Stream(ctx, self.URL, body, header)
	if err != nil {
		if isUsageLimited(responseHeader) {
			return reply{}, &agent.UsageLimitError{Cause: err, Windows: parseResponseUsageWindows(responseHeader)}
		}

		return reply{}, err
	}
	defer func() { _ = stream.Close() }()

	return readReply(stream, yield)
}

func (self *Client) addUserText(text string) {
	self.history = append(self.history, encodeItem(message{
		Role:    userRole,
		Content: []json.RawMessage{encodeItem(textBlock{Type: "text", Text: text})},
	}))
}

func (self *Client) resumeInterruptedTurn() {
	if endsWithAssistantTurn(self.history) {
		self.addUserText(continueInstruction)
	}
}

func (self *Client) buildRequestBody() request {
	body := self.buildBody()
	self.rewrite = self.prefix.Look(body.Tools, body.System, body.Messages)

	return body
}

func (self *Client) buildBody() request {
	return request{
		Model:           self.Model,
		MaxOutputTokens: self.MaxOutputTokens,
		Stream:          true,
		Cache:           self.buildBreakpoint(),
		System:          self.buildSystem(),
		Tools:           self.listOfferedTools(),
		Thinking:        self.chooseThinking(),
		Output:          self.buildOutputConfig(),
		Messages:        encodeMessages(mergeMessages(self.requestHistory.Prepare(self.history))),
	}
}

func (self *Client) chooseThinking() *thinking {
	if self.thinking == nil && self.Effort == "" {
		return &thinking{Type: "enabled"}
	}

	return self.thinking
}

func (self *Client) buildOutputConfig() *outputConfig {
	if self.Effort == "" {
		return nil
	}

	return &outputConfig{Effort: self.Effort}
}

func (self *Client) buildSystem() []textBlock {
	var blocks []textBlock
	if self.identity != "" {
		blocks = append(blocks, textBlock{Type: "text", Text: self.identity, Cache: self.buildBreakpoint()})
	}

	if self.instructions != "" {
		blocks = append(blocks, textBlock{Type: "text", Text: self.instructions, Cache: self.buildBreakpoint()})
	}

	return blocks
}

func (self *Client) buildBreakpoint() *cacheControl {
	return &cacheControl{Type: "ephemeral", TTL: self.cacheTTL}
}

func (self *Client) listOfferedTools() []functionTool {
	if len(self.tools) == 0 {
		return self.tools
	}

	offeredTools := slices.Clone(self.tools)
	offeredTools[len(offeredTools)-1].Cache = self.buildBreakpoint()

	return offeredTools
}

func (self *Client) buildHeaders(token string) http.Header {
	header := self.headerSource(token)
	for name, values := range self.extraHeader {
		header[name] = slices.Clone(values)
	}

	return header
}

func (self *Client) buildSubscriptionHeaders(token string) http.Header {
	header := http.Header{}

	header.Set("Authorization", "Bearer "+token)
	header.Set("Anthropic-Version", Version)
	header.Set("Anthropic-Beta", self.formatBetas())
	header.Set("Anthropic-Dangerous-Direct-Browser-Access", "true")
	header.Set("Accept", "text/event-stream")
	header.Set("User-Agent", UserAgent)
	header.Set("X-App", "cli")

	return header
}

func (self *Client) formatBetas() string {
	if self.cacheTTL == hourCacheTTL {
		return Beta + "," + hourCacheBeta
	}

	return Beta
}

type request struct {
	Model           string            `json:"model"`
	MaxOutputTokens int               `json:"max_tokens"`
	Stream          bool              `json:"stream"`
	Cache           *cacheControl     `json:"cache_control,omitempty"`
	System          []textBlock       `json:"system,omitempty"`
	Tools           []functionTool    `json:"tools,omitempty"`
	Messages        []json.RawMessage `json:"messages"`
	Thinking        *thinking         `json:"thinking,omitempty"`
	Output          *outputConfig     `json:"output_config,omitempty"`
	Thread          *thread.Parameter `json:"thread,omitempty"`
}

type thinking struct {
	Type    string `json:"type"`
	Display string `json:"display,omitempty"`
}

type outputConfig struct {
	Effort string `json:"effort"`
}

type message struct {
	Role    string            `json:"role"`
	Content []json.RawMessage `json:"content"`
}

type textBlock struct {
	Type  string        `json:"type"`
	Text  string        `json:"text"`
	Cache *cacheControl `json:"cache_control,omitempty"`
}

type toolResult struct {
	Type      string `json:"type"`
	ToolUseID string `json:"tool_use_id"`
	Content   any    `json:"content"`
	IsError   bool   `json:"is_error,omitempty"`
}

type imageBlock struct {
	Type   string      `json:"type"`
	Source imageSource `json:"source"`
}

type imageSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

const (
	attachmentNotice  = "Image attached."
	emptyOutputNotice = "No output."
)

func encodeToolOutput(result agent.ToolCallResult) any {
	text := result.Output
	if text == "" {
		text = emptyOutputNotice
	}
	if result.Image.MediaType == "" || len(result.Image.Data) == 0 {
		return text
	}

	return []any{
		textBlock{Type: "text", Text: text},
		textBlock{Type: "text", Text: attachmentNotice},
		imageBlock{
			Type: "image",
			Source: imageSource{
				Type:      "base64",
				MediaType: result.Image.MediaType,
				Data:      base64.StdEncoding.EncodeToString(result.Image.Data),
			},
		},
	}
}
