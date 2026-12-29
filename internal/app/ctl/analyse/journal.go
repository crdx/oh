package analyse

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"crdx.org/oh/internal/app/metrics"
	"crdx.org/oh/internal/app/model"
	"crdx.org/oh/internal/app/subagentrecord"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/session"
)

const (
	unknownProvider = "(unknown)"
	unknownTool     = "(unknown)"
)

type journalMeta struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Effort   string `json:"effort"`
	IsFast   bool   `json:"fast"`

	OfferedTools []string `json:"tools"`

	Choice struct {
		Prices *agent.TokenPrices `json:"prices"`
	} `json:"model_choice"`
}

type journalTally struct {
	statistics   SessionStatistics
	tools        map[string]*ToolStatistics
	offeredTools []string
	meter        metrics.Meter
	usageReports int
	untimedTurns int
	children     []childRecord
}

type childRecord struct {
	name       string
	provider   string
	model      string
	usage      agent.Usage
	spend      float64
	isUnpriced bool
}

func (self childRecord) buildStatistics() SessionStatistics {
	return SessionStatistics{
		Name:     self.name,
		Provider: self.provider,
		Model:    self.model,
		Cache: CacheStatistics{
			InputTokens:       int64(self.usage.InputTokens),
			CachedTokens:      int64(countCacheReads(self.usage)),
			WrittenTokens:     int64(countCacheWrites(self.usage)),
			HourWrittenTokens: int64(countHourCacheWrites(self.usage)),
			OutputTokens:      int64(self.usage.OutputTokens),
		},
		Spend:    self.spend,
		IsPriced: !self.isUnpriced,
	}
}

func countCacheReads(usage agent.Usage) int {
	if usage.Cache == nil {
		return 0
	}
	return usage.Cache.ReadTokens
}

func countCacheWrites(usage agent.Usage) int {
	if usage.Cache == nil {
		return 0
	}
	return usage.Cache.WriteTokens
}

func countHourCacheWrites(usage agent.Usage) int {
	if usage.Cache == nil {
		return 0
	}
	return usage.Cache.HourWriteTokens
}

func analyseFamily(directory string, name string) (SessionStatistics, bool, error) {
	statistics, children, isWhole, err := analyseJournal(directory, name)
	if err != nil {
		return SessionStatistics{}, false, err
	}

	childrenDirectory := session.BuildChildrenDir(directory, name)
	for _, child := range children {
		if !session.Exists(childrenDirectory, child.name) {
			statistics.Subagents = append(statistics.Subagents, child.buildStatistics())
			statistics.MissingSubagents++
			continue
		}
		childStatistics, _, isChildWhole, err := analyseJournal(childrenDirectory, child.name)
		if err != nil {
			return SessionStatistics{}, false, err
		}
		isWhole = isWhole && isChildWhole
		statistics.Subagents = append(statistics.Subagents, asSubagent(childStatistics))
	}

	return statistics, isWhole, nil
}

func analyseJournal(directory string, name string) (SessionStatistics, []childRecord, bool, error) {
	tally := journalTally{
		statistics: SessionStatistics{Name: name},
		tools:      map[string]*ToolStatistics{},
	}

	if err := session.VisitRecords(directory, name, tally.record); err != nil {
		return SessionStatistics{}, nil, false, fmt.Errorf("%s: %w", fmt.Sprintf(tr.AnalysisFailure, name), err)
	}

	statistics, isWhole := tally.finish()

	return statistics, tally.children, isWhole, nil
}

func (self *journalTally) recordChild(event agent.Event) {
	index := slices.IndexFunc(self.children, func(child childRecord) bool { return child.name == event.Subagent })
	if origin, isDecoded := subagentrecord.DecodeOrigin(event); isDecoded && index < 0 {
		self.children = append(self.children, childRecord{
			name:     event.Subagent,
			provider: origin.Choice.Provider,
			model:    origin.Choice.ID,
		})
		return
	}
	if event.Kind != subagentrecord.Finished || index < 0 {
		return
	}
	if usage := subagentrecord.UsageOf(event); usage != nil {
		subagentrecord.AddUsage(&self.children[index].usage, *usage)
	}
	if spend := subagentrecord.SpendOf(event); spend != nil {
		self.children[index].spend += *spend
	} else {
		self.children[index].isUnpriced = true
	}
}

func (self *journalTally) record(line session.Line) error {
	if line.Time.After(self.statistics.EndedAt) {
		self.statistics.EndedAt = line.Time
	}

	switch line.Kind {
	case session.Head:
		var meta journalMeta
		if err := json.Unmarshal(line.Meta, &meta); err != nil {
			return err
		}
		self.statistics.Provider = meta.Provider
		self.statistics.Model = meta.Model
		self.statistics.Effort = meta.Effort
		self.offeredTools = meta.OfferedTools
		self.meter = metrics.NewMeter(meta.Choice.Prices, meta.IsFast)
		self.statistics.StartedAt = line.Time
	case session.TurnCompletion:
		self.statistics.Activity.Turns++
		if line.Turn == nil || line.Turn.Took <= 0 {
			self.untimedTurns++
			break
		}
		self.statistics.Activity.TurnTime += line.Turn.Took
		self.statistics.Activity.LongestTurn = max(self.statistics.Activity.LongestTurn, line.Turn.Took)
	case session.Event:
		if line.Event != nil {
			self.recordEvent(*line.Event)
		}
	case session.Item, session.TurnAbandonment:
	}

	return nil
}

func (self *journalTally) recordEvent(event agent.Event) {
	if event.Subagent != "" {
		self.recordChild(event)
		return
	}
	switch event.Kind {
	case agent.UserMessageEvent:
		self.statistics.Activity.Prompts++
	case agent.ModelMessageEvent:
		self.statistics.Activity.Replies++
	case agent.ModelReasoningEvent:
		self.statistics.Activity.ReasoningBlocks++
	case agent.ToolCallRequestEvent:
		self.statistics.Activity.ToolCalls++
	case agent.ToolCallResultEvent:
		self.recordToolCall(event)
	case agent.RetryingEvent:
		self.statistics.Faults.Retries++
	case metrics.RequestCompressionRejected:
		self.statistics.Faults.CompressionRejections++
	case agent.InterruptionEvent:
		self.statistics.Faults.Interruptions++
	case agent.FailureEvent:
		self.statistics.Faults.Failures++
	case agent.SilentTurnEvent:
		self.statistics.Faults.SilentTurns++
	case agent.PrefixRewriteEvent:
		self.statistics.Faults.PrefixRewrites++
	case agent.StateChangeEvent:
		if isFast, isFastMode := model.DecodeFastMode(event); isFastMode {
			self.meter.SetFast(isFast)
		}
	case agent.StartupEvent:
	}

	self.recordUsage(event)
}

func (self *journalTally) recordToolCall(event agent.Event) {
	name := event.Name
	if len(self.offeredTools) > 0 && !slices.Contains(self.offeredTools, name) {
		name = unknownTool
	}

	statistics := self.tools[name]
	if statistics == nil {
		statistics = &ToolStatistics{Name: name}
		self.tools[name] = statistics
	}

	statistics.Calls++
	statistics.Took += event.Took

	switch event.Status {
	case agent.ErrorStatus:
		statistics.Failures++
	case agent.CancelledStatus:
		statistics.Cancellations++
	case agent.InfoStatus, agent.SuccessStatus, agent.WarningStatus:
	}
}

func (self *journalTally) recordUsage(event agent.Event) {
	if event.Usage == nil {
		return
	}
	self.meter.Charge(*event.Usage)

	if event.Usage.InputTokens <= 0 {
		self.statistics.Cache.recordLateOutput(int64(event.Usage.OutputTokens))
		return
	}

	self.usageReports++
	if event.Usage.Cache == nil {
		return
	}

	self.statistics.Cache.record(usageReport{
		inputTokens:       int64(event.Usage.InputTokens),
		cachedTokens:      int64(event.Usage.Cache.ReadTokens),
		writtenTokens:     int64(event.Usage.Cache.WriteTokens),
		hourWrittenTokens: int64(event.Usage.Cache.HourWriteTokens),
		outputTokens:      int64(event.Usage.OutputTokens),
	})
}

func (self *journalTally) finish() (SessionStatistics, bool) {
	statistics := self.statistics
	if statistics.Provider == "" {
		statistics.Provider = unknownProvider
	}

	statistics.Activity.Sessions = 1
	statistics.Activity.SessionTime = statistics.MeasureDuration()
	statistics.Faults.Sessions = 1
	statistics.Spend, statistics.IsPriced = self.meter.GetSpend()

	statistics.Tools = make([]ToolStatistics, 0, len(self.tools))
	for _, toolStatistics := range self.tools {
		statistics.Tools = append(statistics.Tools, *toolStatistics)
	}
	slices.SortFunc(statistics.Tools, func(first ToolStatistics, second ToolStatistics) int {
		return strings.Compare(first.Name, second.Name)
	})

	isUnanswered := self.usageReports == 0 &&
		statistics.Cache.OutputTokens == 0 &&
		statistics.Activity.Replies == 0
	isAnswered := statistics.Activity.Replies > 0 || statistics.Activity.ToolCalls > 0
	isMeasured := self.usageReports > 0 &&
		statistics.Cache.Requests == self.usageReports &&
		(statistics.Cache.OutputTokens > 0 || !isAnswered)
	isWhole := (isUnanswered || isMeasured) && self.untimedTurns == 0

	if isWhole && isMeasured {
		statistics.Cache.Sessions = 1
	}

	return statistics, isWhole
}
