package agent

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"crdx.org/oh/pkg/tool"
)

type Provider interface {
	Configure(systemPrompt string, tools []tool.Definition)
	AddUserMessage(text string)
	AddToolResults(toolResults []ToolCallResult)
	Send(ctx context.Context, yield Yield) (Reply, error)
}

var (
	ErrNoState       = errors.New("the provider does not expose conversation state")
	ErrStateReplaced = errors.New("the provider replaced append-only conversation state")
	ErrNoListing     = errors.New("it lists no models of its own, and only the registry describes it")
)

type State interface {
	Dump() []json.RawMessage
	Load(items []json.RawMessage)
}

type Wire string

const (
	CompletionsWire Wire = "completions"
	ResponsesWire   Wire = "responses"
	MessagesWire    Wire = "messages"
)

type Model struct {
	ID                  string       `json:"id"`
	Name                string       `json:"name,omitempty"`
	EffortLevels        []string     `json:"efforts,omitempty"`
	IsEffortless        bool         `json:"effortless,omitempty"`
	ContextWindowTokens int          `json:"context,omitempty"`
	MaxOutputTokens     int          `json:"output,omitempty"`
	Prices              *TokenPrices `json:"prices,omitempty"`
	Wire                Wire         `json:"wire,omitempty"`
}

type TokenRates struct {
	Input      float64 `json:"input,omitempty"`
	Output     float64 `json:"output,omitempty"`
	CacheRead  float64 `json:"cache_read,omitempty"`
	CacheWrite float64 `json:"cache_write,omitempty"`
}

type TokenPrices struct {
	TokenRates

	LongPrompt     LongPromptRates `json:"long_prompt,omitzero"`
	FastMultiplier float64         `json:"fast_multiplier,omitempty"`
}

type LongPromptRates struct {
	TokenRates

	AboveTokens int `json:"above"`
}

func (self TokenPrices) IsKnown() bool {
	return self.Input > 0 || self.Output > 0 || self.CacheRead > 0 || self.CacheWrite > 0
}

func (self TokenPrices) ForRequest(promptTokens int, isFast bool) TokenRates {
	rates := self.TokenRates
	if self.LongPrompt.AboveTokens > 0 && promptTokens > self.LongPrompt.AboveTokens {
		rates = self.LongPrompt.TokenRates
	}
	if isFast && self.FastMultiplier > 0 {
		rates.Input *= self.FastMultiplier
		rates.Output *= self.FastMultiplier
		rates.CacheRead *= self.FastMultiplier
		rates.CacheWrite *= self.FastMultiplier
	}

	return rates
}

const (
	representativeFreshTokens  = 947
	representativeReadTokens   = 167530
	representativeWriteTokens  = 2667
	representativeOutputTokens = 467
	representativePromptTokens = representativeFreshTokens + representativeReadTokens + representativeWriteTokens
)

func (self TokenPrices) EstimateRequestCost(isFast bool) float64 {
	rates := self.ForRequest(representativePromptTokens, isFast)

	readPrice := rates.CacheRead
	if readPrice <= 0 {
		readPrice = rates.Input
	}
	writePrice := rates.CacheWrite
	if writePrice <= 0 {
		writePrice = rates.Input
	}

	return (representativeFreshTokens*rates.Input +
		representativeReadTokens*readPrice +
		representativeWriteTokens*writePrice +
		representativeOutputTokens*rates.Output) / TokensPerPricedUnit
}

type Lister interface {
	ListModels(context context.Context) ([]Model, error)
}

type UsageWindow struct {
	Duration  time.Duration `json:"duration"`
	Percent   float64       `json:"percent"`
	ResetsAt  time.Time     `json:"resets_at"`
	Scope     string        `json:"scope,omitempty"`
	IsLimited bool          `json:"limited,omitempty"`
}

type ContextWindowReporter interface {
	FetchContextWindow(ctx context.Context) (int, error)
}

type UsageReporter interface {
	IsAvailable() bool
	ReportUsageWindows(context context.Context) ([]UsageWindow, error)
}

type UsageAvailability int

const (
	UsageAvailabilityUnknown UsageAvailability = iota
	UsageAvailabilityAllowed
	UsageAvailabilityLimited
)

type UsageProbe struct {
	Windows      []UsageWindow
	Availability UsageAvailability
	RefreshAfter time.Duration
}

type UsageProber interface {
	ProbeUsage(context context.Context) (UsageProbe, error)
}

type UsageLimitError struct {
	Cause   error
	Windows []UsageWindow
}

func (self *UsageLimitError) Error() string {
	return self.Cause.Error()
}

func (self *UsageLimitError) Unwrap() error {
	return self.Cause
}

func (*UsageLimitError) CanRetry() bool {
	return false
}

func (*UsageLimitError) RetryAfter() time.Duration {
	return 0
}

type Output struct {
	Kind       Kind
	Text       string
	Done       bool
	AwaitUsage bool
	Usage      *Usage
}

type Yield func(Output) bool

type Delta struct {
	Kind Kind
	Text string
}

type Update struct {
	Delta *Delta
	Event *Event
}

type Reply struct {
	Calls         []ToolCall
	Usage         Usage
	PrefixRewrite string
}

type Usage struct {
	InputTokens  int         `json:"input_tokens,omitempty"`
	OutputTokens int         `json:"output_tokens,omitempty"`
	Cache        *CacheUsage `json:"cache,omitempty"`
}

type CacheUsage struct {
	ReadTokens      int `json:"read_tokens"`
	WriteTokens     int `json:"write_tokens,omitempty"`
	HourWriteTokens int `json:"hour_write_tokens,omitempty"`
}

type ToolCall struct {
	ID        string
	Name      string
	Arguments string
}

type ToolCallResult struct {
	ID      string
	Output  string
	Image   tool.Image
	IsError bool
}

type Kind string

const (
	StartupEvent         Kind = "session_startup"
	UserMessageEvent     Kind = "user_message"
	SilentTurnEvent      Kind = "silent_turn"
	PrefixRewriteEvent   Kind = "prefix_rewrite"
	ModelReasoningEvent  Kind = "model_reasoning"
	ModelMessageEvent    Kind = "model_message"
	ToolCallRequestEvent Kind = "tool_call_request"
	ToolCallResultEvent  Kind = "tool_call_result"
	StateChangeEvent     Kind = "state_change"
	InterruptionEvent    Kind = "turn_interruption"
	RetryingEvent        Kind = "request_retry"
	FailureEvent         Kind = "turn_failure"
)

const TitleStateKey = "title"

type TitleState struct {
	Title string `json:"title"`
}

func ParseTitle(event Event) (string, bool) {
	if event.Kind != StateChangeEvent || event.Name != TitleStateKey {
		return "", false
	}

	var state TitleState
	if err := json.Unmarshal(event.State, &state); err != nil || state.Title == "" {
		return "", false
	}

	return state.Title, true
}

type Retriable interface {
	error

	CanRetry() bool
	RetryAfter() time.Duration
}

type Resumable interface {
	error

	IsResumable() bool
}

type CallFaulted interface {
	error

	GetFaultedCall() ToolCall
}

type FallbackRendering struct {
	RenderingKind string               `json:"rendering_kind,omitempty"`
	Subject       string               `json:"render,omitempty"`
	Note          string               `json:"detail,omitempty"`
	PathLine      string               `json:"path_line,omitempty"`
	Emphasis      tool.Emphasis        `json:"emphasis,omitzero"`
	Continuation  []tool.CallRendering `json:"continuation,omitempty"`
	Intent        string               `json:"intent,omitempty"`
	Mentions      []string             `json:"mentions,omitempty"`
	ShowOutput    bool                 `json:"show_output,omitempty"`
	ReportsStatus bool                 `json:"reports_status,omitempty"`
	MarksSuccess  bool                 `json:"marks_success,omitempty"`
}

func (self *FallbackRendering) Describe(toolCall tool.ToolCall) {
	self.SetRendering(toolCall.GetRendering())
}

func (self *FallbackRendering) SetRendering(rendering tool.CallRendering) {
	self.RenderingKind = rendering.Kind
	self.Subject = rendering.Subject
	self.Note = rendering.Qualifier
	self.PathLine = rendering.PathLine
	self.Emphasis = rendering.Emphasis
	self.Continuation = slices.Clone(rendering.Continuation)
	self.Intent = rendering.Intent
	self.Mentions = slices.Clone(rendering.Mentions)
	self.ShowOutput = rendering.ShowOutput
	self.ReportsStatus = rendering.ReportsStatus
}

type Status string

const (
	InfoStatus      Status = "info"
	SuccessStatus   Status = "success"
	WarningStatus   Status = "warning"
	ErrorStatus     Status = "error"
	CancelledStatus Status = "cancelled"
)

type Event struct {
	FallbackRendering

	Kind      Kind                  `json:"kind"`
	Subagent  string                `json:"subagent,omitempty"`
	Task      string                `json:"task,omitempty"`
	Run       int                   `json:"run,omitempty"`
	Text      string                `json:"text,omitempty"`
	Failure   *Failure              `json:"failure,omitempty"`
	ID        string                `json:"id,omitempty"`
	Name      string                `json:"name,omitempty"`
	Arguments string                `json:"arguments,omitempty"`
	Status    Status                `json:"status,omitempty"`
	Reason    string                `json:"reason,omitempty"`
	Took      time.Duration         `json:"took,omitempty"`
	Attempt   int                   `json:"attempt,omitempty"`
	Metrics   *tool.ToolCallMetrics `json:"stats,omitempty"`
	State     json.RawMessage       `json:"state,omitempty"`
	Usage     *Usage                `json:"usage,omitempty"`

	RecordedAt time.Time `json:"-"`
}

type Agent struct {
	provider         Provider
	registeredTools  map[string]tool.Tool
	enabledToolNames map[string]struct{}
	owners           map[string]tool.Tool
	state            []json.RawMessage

	retryWaitsPassAtOnce bool
}
