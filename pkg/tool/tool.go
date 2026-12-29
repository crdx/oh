package tool

import (
	"context"
	"encoding/json"
	"time"

	"crdx.org/oh/pkg/strutil"
)

type Tool interface {
	GetName() string
	GetDescription() string
	GetSchema() Schema
	GetRevision() string
	IsConcurrent() bool
	GetStateKey() string
	Render(arguments string) (CallRendering, bool)
	Parse(arguments string) (ToolCall, error)
	Restore(state json.RawMessage) error
}

type SuccessMarker interface {
	MarksSuccess() bool
}

type Restartable interface {
	IsRestartable() bool
}

type BackgroundStarter interface {
	StartsInBackground() bool
}

type SchemaParser interface {
	ParseUnder(schema Schema, arguments string) (ToolCall, error)
	RenderUnder(schema Schema, arguments string) (CallRendering, bool)
}

func ParseUnder(subject Tool, schema Schema, arguments string) (ToolCall, error) {
	if parser, isParser := subject.(SchemaParser); isParser {
		return parser.ParseUnder(schema, arguments)
	}

	return subject.Parse(arguments)
}

func RenderUnder(subject Tool, schema Schema, arguments string) (CallRendering, bool) {
	if parser, isParser := subject.(SchemaParser); isParser {
		return parser.RenderUnder(schema, arguments)
	}

	return subject.Render(arguments)
}

func MarksSuccess(subject Tool) bool {
	marker, isMarker := subject.(SuccessMarker)
	return isMarker && marker.MarksSuccess()
}

func IsRestartable(subject Tool) bool {
	restartable, isRestartable := subject.(Restartable)
	return isRestartable && restartable.IsRestartable()
}

func StartsInBackground(subject Tool) bool {
	starter, isStarter := subject.(BackgroundStarter)
	return isStarter && starter.StartsInBackground()
}

type ToolCall interface {
	GetRendering() CallRendering
	GetTimeLimit() time.Duration
	Exec(ctx context.Context) (ToolCallResult, error)
}

type CallRendering struct {
	Kind          string          `json:"kind,omitempty"`
	Subject       string          `json:"render,omitempty"`
	Qualifier     string          `json:"detail,omitempty"`
	PathLine      string          `json:"path_line,omitempty"`
	Emphasis      Emphasis        `json:"emphasis,omitzero"`
	Continuation  []CallRendering `json:"continuation,omitempty"`
	Intent        string          `json:"intent,omitempty"`
	Mentions      []string        `json:"mentions,omitempty"`
	ShowOutput    bool            `json:"show_output,omitempty"`
	ReportsStatus bool            `json:"reports_status,omitempty"`
}

func (self CallRendering) HasArguments() bool {
	return self.Subject != "" || self.Qualifier != "" || len(self.Continuation) > 0 || self.Intent != ""
}

type ToolCallResult struct {
	Output    string
	IsPending bool
	Task      string
	Run       int
	Image     Image
	Metrics   ToolCallMetrics
	State     json.RawMessage
	FileLines FileLines
}

type FileLines struct {
	First int
	Total int
}

type ToolCallMetrics struct {
	Kind            string        `json:"kind,omitempty"`
	CPUTime         time.Duration `json:"cpu_time,omitempty"`
	PeakMemory      uint64        `json:"peak_memory,omitempty"`
	Lines           int64         `json:"lines,omitempty"`
	Bytes           int64         `json:"bytes,omitempty"`
	TotalBytes      int64         `json:"total_bytes,omitempty"`
	EstimatedTokens int64         `json:"estimated_tokens,omitempty"`
	AddedLines      int64         `json:"added,omitempty"`
	RemovedLines    int64         `json:"removed,omitempty"`
	IsTruncated     bool          `json:"truncated,omitempty"`
}

const (
	MetricOutput    = "output"
	MetricResources = "resources"
	MetricRead      = "read"
	MetricList      = "list"
	MetricImage     = "image"
	MetricWrite     = "write"
	MetricDiff      = "diff"
	MetricSearch    = "search"
)

func GetMetrics(output string) ToolCallMetrics {
	bytes := int64(len(output))

	return ToolCallMetrics{
		Kind:  MetricOutput,
		Lines: int64(len(strutil.SplitLines(output))),
		Bytes: bytes,
	}
}

type EmphasisKind string

const (
	EmphasisSyntax EmphasisKind = "syntax"
	EmphasisFocus  EmphasisKind = "focus"
	EmphasisLead   EmphasisKind = "lead"
)

type Emphasis struct {
	Kind   EmphasisKind `json:"kind"`
	Value  string       `json:"value"`
	Source string       `json:"-"`
}

type Renderer[T any] func(args T) CallRendering

type Validator[T any] func(args T) error

type Decoder[T any] func(arguments string) (T, error)

type ResultExecutor[T any] func(ctx context.Context, args T) (ToolCallResult, error)

type Restorer func(state json.RawMessage) error

type Executor[T any] func(ctx context.Context, args T) (string, error)

type MetricsExecutor[T any] func(ctx context.Context, args T) (string, ToolCallMetrics, error)
