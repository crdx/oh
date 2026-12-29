package subagents

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/interrupt"
	"crdx.org/oh/internal/app/metrics"
	"crdx.org/oh/internal/app/model"
	"crdx.org/oh/internal/app/record"
	"crdx.org/oh/internal/app/store"
	"crdx.org/oh/internal/app/subagentrecord"
	"crdx.org/oh/internal/app/toolset"
	"crdx.org/oh/internal/req"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/session"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/toolbox/messageparent"
	"crdx.org/oh/pkg/toolbox/subagent"
)

const (
	defaultConcurrency    = 5
	maxChildLife          = 30 * time.Minute
	modelSelectionGuide   = "Choose a model for each task, and copy its selection exactly."
	noEligibleModels      = "No eligible subagent models are available."
	noEligibleModelsError = "no eligible subagent models are available"
)

type Child struct {
	Name            string
	FrozenTools     []store.ToolDefinition
	History         []agent.Event
	Choice          model.Choice
	Selection       model.Selection
	Workspace       string
	Caps            caps.Set
	Directory       string
	Scratch         string
	ScratchRoot     *os.Root
	SharedPrompt    string
	ModelPrompt     string
	SystemPrompt    string
	Observer        req.Observer
	EnsurePersisted func() error
	MessageParent   messageparent.Parent
}

type Worker struct {
	Agent        *agent.Agent
	Tools        []tool.Tool
	SystemPrompt string
	Changes      []agent.Event
	Close        func()
}

type Factory func(context.Context, Child) (Worker, error)

type ChildModel struct {
	Choice       model.Choice
	Selection    model.Selection
	Label        string
	Description  string
	SystemPrompt string
	Members      []ChildModel
}

func (self ChildModel) formatTitle() string {
	if self.Label != "" {
		return self.Label
	}
	return self.Selection.String()
}

type Options struct {
	Directory           string
	Scratch             string
	Parent              string
	Models              []ChildModel
	Meta                store.Meta
	Factory             Factory
	PickName            func(int) int
	EnsureParent        func() error
	Workspace           func(path string) (string, error)
	RevalidateWorkspace func(path string) error
	Caps                func() caps.Set
	ScratchNote         func(name string) string
	Concurrency         int
	Now                 func() time.Time
	JournalPath         func(name string) string
	ReserveMember       func(label string, members []ChildModel) (ChildModel, error)
}

type Snapshot struct {
	Name       string
	Alias      string
	Task       string
	Intent     string
	Workspace  string
	SessionID  string
	State      subagentrecord.State
	StartedAt  time.Time
	EndedAt    time.Time
	ActivityAt time.Time
	Answer     string
	Failure    string
}

type Progress struct {
	Snapshot

	Model    ChildModel
	IsTimed  bool
	Duration time.Duration
}

type child struct {
	Snapshot

	conversationMutex sync.Mutex

	cancel       context.CancelFunc
	over         chan struct{}
	stopReason   string
	caps         caps.Set
	choice       model.Choice
	selection    model.Selection
	label        string
	modelPrompt  string
	usage        agent.Usage
	meter        metrics.Meter
	inbox        *agent.Interjections
	toolCalls    int
	lastIntent   string
	activityKind agent.Kind
	liveActivity string
	proseKind    agent.Kind
	prose        strings.Builder
}

type Catalogue struct {
	Models      []ChildModel
	Concurrency int
}

type Manager struct {
	catalogue   Catalogue
	launchMutex sync.Mutex
	eventMutex  sync.Mutex
	mutex       sync.Mutex
	options     Options
	children    map[string]*child
	order       []string
	scratchRoot *os.Root
	events      chan agent.Event
	activity    chan struct{}
	closed      bool
	workers     sync.WaitGroup
	closeOnce   sync.Once
}

func New(options Options) (*Manager, error) {
	parentRoot, err := os.OpenRoot(options.Scratch)
	if err != nil {
		return nil, err
	}
	defer func() { _ = parentRoot.Close() }()
	if err := parentRoot.Mkdir(ScratchName, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, fmt.Errorf("create subagent scratch root: %w", err)
	}
	scratchRoot, err := parentRoot.OpenRoot(ScratchName)
	if err != nil {
		return nil, err
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	if options.JournalPath == nil {
		options.JournalPath = func(name string) string { return session.BuildJournalPath(options.Directory, name) }
	}
	return &Manager{
		catalogue:   withDefaultConcurrency(Catalogue{Models: options.Models, Concurrency: options.Concurrency}),
		options:     options,
		children:    make(map[string]*child),
		scratchRoot: scratchRoot,
		events:      make(chan agent.Event, 256),
		activity:    make(chan struct{}, 1),
	}, nil
}

func (self *Manager) GetEvents() <-chan agent.Event { return self.events }

func (self *Manager) GetActivity() <-chan struct{} { return self.activity }

func (self *Manager) GetDirectory() string { return self.options.Directory }

func (self *Manager) Restore(events []agent.Event) []agent.Event {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	for _, event := range events {
		if event.Subagent == "" {
			continue
		}
		if event.Kind == subagentrecord.Started {
			self.restoreStart(event)
			continue
		}
		if current := self.children[event.Subagent]; current != nil {
			current.restoreFact(event)
		}
	}
	finishes := BuildEndings(self.options.Directory, events)
	for _, finish := range finishes {
		if current := self.children[finish.Subagent]; current != nil {
			current.State = subagentrecord.Ended
			current.Answer = finish.Text
			current.Failure = subagentrecord.FailureOf(finish)
			if usage := subagentrecord.UsageOf(finish); usage != nil {
				current.usage = *usage
			}
		}
	}
	return finishes
}

func (self *child) restoreFact(event agent.Event) {
	if event.Kind == subagentrecord.Sent {
		self.State = subagentrecord.Running
	}
	if event.Kind == subagentrecord.Finished {
		self.State = subagentrecord.State(event.Name)
		self.Answer = event.Text
		self.Failure = subagentrecord.FailureOf(event)
		if usage := subagentrecord.UsageOf(event); usage != nil {
			self.usage = *usage
		}
	}
}

var childLifeKinds = []agent.Kind{subagentrecord.Started, subagentrecord.Sent, subagentrecord.Finished}

func BuildEndings(directory string, events []agent.Event) []agent.Event {
	isLive := map[string]bool{}
	openingMessages := map[string]string{}
	var order []string
	for _, event := range events {
		if event.Kind == subagentrecord.Started && !slices.Contains(order, event.Subagent) {
			order = append(order, event.Subagent)
		}
		if !slices.Contains(childLifeKinds, event.Kind) {
			continue
		}
		if event.Kind != subagentrecord.Finished && !isLive[event.Subagent] {
			openingMessages[event.Subagent] = event.Text
		}
		isLive[event.Subagent] = event.Kind != subagentrecord.Finished
	}
	var finishes []agent.Event
	for _, name := range order {
		if !isLive[name] {
			continue
		}
		answer, outcome := readUnfinishedRun(directory, name, openingMessages[name])
		finishes = append(finishes, subagentrecord.BuildFinishedEvent(
			name, subagentrecord.Ended, answer, subagentrecord.BuildFailure(unfinishedReason), outcome,
		))
	}
	return finishes
}

const unfinishedReason = "parent process ended before the subagent completed"

func readUnfinishedRun(directory string, name string, openingMessage string) (string, subagentrecord.Outcome) {
	storedSession, err := store.Read(directory, name)
	if err != nil {
		return "", subagentrecord.Outcome{}
	}
	start, openingStart := 0, -1
	for index, event := range storedSession.Events {
		if event.Kind != agent.UserMessageEvent {
			continue
		}
		start = index
		if event.Text == openingMessage {
			openingStart = index
		}
	}
	if openingStart >= 0 {
		start = openingStart
	}
	var choice model.Choice
	if storedSession.Meta.ModelChoice != nil {
		choice = *storedSession.Meta.ModelChoice
	}
	usage, meter := agent.Usage{}, metrics.NewMeter(choice.Prices, storedSession.Meta.IsFast)
	for _, event := range storedSession.Events[start:] {
		if subagentrecord.IsCounted(event) {
			subagentrecord.AddUsage(&usage, *event.Usage)
			meter.Charge(*event.Usage)
		}
	}
	return findRunAnswer(storedSession.Events[start:]), subagentrecord.Outcome{Usage: &usage, Spend: measureSpend(choice, meter)}
}

const answerSeparator = "\n\n"

var answerBoundaryKinds = []agent.Kind{
	agent.ModelMessageEvent,
	agent.UserMessageEvent,
	agent.ToolCallRequestEvent,
	agent.ToolCallResultEvent,
}

func findRunAnswer(events []agent.Event) string {
	var answers []string
	lastAnswer := ""
	lastKind := agent.Kind("")
	for _, event := range events {
		if !slices.Contains(answerBoundaryKinds, event.Kind) {
			continue
		}
		if event.Kind == agent.ModelMessageEvent {
			lastAnswer = event.Text
		}
		if event.Kind == agent.UserMessageEvent && lastKind == agent.ModelMessageEvent && lastAnswer != "" {
			answers = append(answers, lastAnswer)
			lastAnswer = ""
		}
		lastKind = event.Kind
	}
	if lastAnswer != "" {
		answers = append(answers, lastAnswer)
	}
	return strings.Join(answers, answerSeparator)
}

func buildClosedChannel() chan struct{} {
	over := make(chan struct{})
	close(over)
	return over
}

func (self *Manager) Start(ctx context.Context, sharedPrompt string, tasks []subagent.Task) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	self.launchMutex.Lock()
	defer self.launchMutex.Unlock()
	self.mutex.Lock()
	isClosed, liveCount, siblings, concurrency := self.closed, self.countLive(), self.listTakenNames(), self.catalogue.Concurrency
	self.mutex.Unlock()
	if isClosed {
		return "", errors.New("subagent manager is closed")
	}
	if len(tasks) == 0 || liveCount+len(tasks) > concurrency {
		return "", fmt.Errorf("at most %d subagents may run at once", concurrency)
	}
	selectedModels, err := self.selectModels(tasks)
	if err != nil {
		return "", err
	}
	if err := self.refuseTakenAliases(tasks); err != nil {
		return "", err
	}
	for _, task := range tasks {
		if task.Alias != "" {
			siblings = append(siblings, task.Alias)
		}
	}
	if self.options.EnsureParent != nil {
		if err := self.options.EnsureParent(); err != nil {
			return "", err
		}
	}
	selectedModels, err = self.reserveMembers(selectedModels)
	if err != nil {
		return "", err
	}
	type reservation struct {
		current *child
		writer  *store.Writer
		start   func()
	}
	var reservations []reservation
	discard := func() {
		for _, place := range reservations {
			_ = place.writer.Close()
		}
	}
	for index, task := range tasks {
		workspace, err := self.options.Workspace(task.Workspace)
		if err != nil {
			discard()
			return "", err
		}
		name, err := self.pickName(siblings)
		if err != nil {
			discard()
			return "", err
		}
		childModel := selectedModels[index]
		siblings = append(siblings, name)
		writer, err := store.CreateNamed(self.options.Directory, name, self.buildChildMeta(workspace, childModel))
		if err != nil {
			discard()
			return "", err
		}
		current := &child{
			choice:      childModel.Choice,
			selection:   childModel.Selection,
			label:       childModel.Label,
			modelPrompt: childModel.SystemPrompt,
			meter:       metrics.NewMeter(childModel.Choice.Prices, childModel.Selection.IsFast),
			Name:        name,
			Alias:       task.Alias,
			Task:        task.Prompt,
			Intent:      task.Intent,
			Workspace:   workspace,
			SessionID:   writer.GetID(),
			State:       subagentrecord.Running,
			StartedAt:   self.options.Now(),
		}
		childContext := self.prepare(ctx, current)
		reservations = append(reservations, reservation{
			writer:  writer,
			current: current,
			start: func() {
				self.launch(childContext, current, writer, nil, sharedPrompt, current.Task)
			},
		})
	}
	var names []string
	self.mutex.Lock()
	for _, place := range reservations {
		self.children[place.current.Name] = place.current
		self.order = append(self.order, place.current.Name)
		names = append(names, place.current.formatTitle())
	}
	self.mutex.Unlock()
	for _, place := range reservations {
		current := place.current
		self.events <- subagentrecord.BuildStartedEvent(current.Name, current.SessionID, current.Task, subagentrecord.Origin{
			Choice:    current.choice,
			Label:     current.label,
			Workspace: current.Workspace,
			Intent:    current.Intent,
			Alias:     current.Alias,
		})
		place.start()
	}
	return "started " + strings.Join(names, ", ") + "; " + self.formatRunningAgainstLimit(), nil
}

func (self *Manager) Send(ctx context.Context, name string, message string) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	self.launchMutex.Lock()
	defer self.launchMutex.Unlock()
	self.mutex.Lock()
	name = self.resolve(name)
	self.mutex.Unlock()
	if isQueued, over := self.queue(name, message); isQueued {
		return "queued for " + name, nil
	} else if over != nil {
		select {
		case <-over:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	self.mutex.Lock()
	current := self.children[name]
	err := self.refuseSend(name, current)
	sessionID := ""
	if current != nil {
		sessionID = current.SessionID
	}
	self.mutex.Unlock()
	if err != nil {
		return "", err
	}
	if err := self.refuseFollowUp(current); err != nil {
		return "", err
	}
	storedSession, err := store.Read(self.options.Directory, name)
	if errors.Is(err, session.ErrNotFound) {
		return "", fmt.Errorf("the conversation of %s is gone, so it cannot take a follow-up", name)
	}
	if err != nil {
		return "", err
	}
	if storedSession.ID != sessionID {
		return "", fmt.Errorf("the conversation stored as %s is not the one this session started, so it cannot take a follow-up", name)
	}
	if storedSession.Meta.ModelChoice == nil {
		return "", fmt.Errorf("the conversation of %s records no model, so it cannot take a follow-up", name)
	}
	writer, err := store.Open(self.options.Directory, name)
	if err != nil {
		return "", err
	}
	self.mutex.Lock()
	current.choice = *storedSession.Meta.ModelChoice
	current.selection = buildRecordedSelection(storedSession.Meta)
	current.State = subagentrecord.Running
	current.Answer = ""
	current.Failure = ""
	current.stopReason = ""
	current.usage = agent.Usage{}
	current.meter = metrics.NewMeter(current.choice.Prices, current.selection.IsFast)
	current.toolCalls = 0
	current.lastIntent = ""
	current.StartedAt = self.options.Now()
	current.EndedAt = time.Time{}
	childContext := self.prepare(ctx, current)
	self.mutex.Unlock()
	self.events <- subagentrecord.BuildSentEvent(name, message)
	self.launch(childContext, current, writer, storedSession, "", message)
	return "sent to " + name, nil
}

func (self *Manager) Broadcast(ctx context.Context, message string) ([]string, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	self.launchMutex.Lock()
	defer self.launchMutex.Unlock()
	self.mutex.Lock()
	var runningNames []string
	for _, childName := range self.order {
		if self.children[childName].State == subagentrecord.Running {
			runningNames = append(runningNames, childName)
		}
	}
	self.mutex.Unlock()
	var queuedNames []string
	for _, childName := range runningNames {
		if isQueued, _ := self.queue(childName, message); isQueued {
			queuedNames = append(queuedNames, childName)
		}
	}
	if len(queuedNames) == 0 {
		return nil, errors.New("no subagent is running; send one a message by name to wake it up")
	}
	return queuedNames, nil
}

func (self *Manager) ListProgress() []Progress {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	progress := make([]Progress, 0, len(self.order))
	for _, childName := range self.order {
		current := self.children[childName]
		var duration time.Duration
		if !current.StartedAt.IsZero() {
			endedAt := current.EndedAt
			if current.State.IsLive() || endedAt.IsZero() {
				endedAt = self.options.Now()
			}
			duration = endedAt.Sub(current.StartedAt)
		}
		progress = append(progress, Progress{
			Snapshot: current.Snapshot,
			Model:    ChildModel{Choice: current.choice, Selection: current.selection, Label: current.label},
			IsTimed:  !current.StartedAt.IsZero(),
			Duration: duration,
		})
	}
	return progress
}

func (self *Manager) ReadConversation(name string, refresh func() error) (agent.Delta, bool, error) {
	if self == nil {
		return agent.Delta{}, false, refresh()
	}
	self.mutex.Lock()
	current := self.children[name]
	self.mutex.Unlock()
	if current == nil {
		return agent.Delta{}, false, refresh()
	}
	current.conversationMutex.Lock()
	defer current.conversationMutex.Unlock()
	if err := refresh(); err != nil {
		return agent.Delta{}, false, err
	}
	self.mutex.Lock()
	defer self.mutex.Unlock()
	if !current.State.IsLive() || current.prose.Len() == 0 {
		return agent.Delta{}, current.State.IsLive(), nil
	}
	return agent.Delta{Kind: current.proseKind, Text: current.prose.String()}, true, nil
}

func (self *Manager) ListSnapshots() []Snapshot {
	snapshots, _ := self.collectSnapshots(nil)
	return snapshots
}

func (self *Manager) FormatScratchNote(name string) string {
	if self == nil || self.options.ScratchNote == nil {
		return ""
	}
	return " (" + self.options.ScratchNote(name) + ")"
}

func (self *Manager) GetAlias(name string) string {
	if self == nil {
		return ""
	}
	self.mutex.Lock()
	defer self.mutex.Unlock()
	if current := self.children[name]; current != nil {
		return current.Alias
	}
	return ""
}

func (self *Manager) GetConcurrency() int {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	return self.catalogue.Concurrency
}

func (self *Manager) Reconfigure(catalogue Catalogue) {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	self.catalogue = withDefaultConcurrency(catalogue)
}

func (self *Manager) DescribeModels() string {
	self.mutex.Lock()
	models := self.catalogue.Models
	self.mutex.Unlock()
	if len(models) == 0 {
		return noEligibleModels
	}
	return modelSelectionGuide + "\n\n" + describeSelections(models)
}

func describeSelections(models []ChildModel) string {
	lines := make([]string, 0, len(models))
	for _, candidate := range models {
		line := "- " + candidate.formatTitle()
		if candidate.Description != "" {
			line += ": " + candidate.Description
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func (self *Manager) CalculateLiveSpend() (float64, bool) {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	spend, isPriced := 0.0, true
	for _, current := range self.children {
		if !current.State.IsLive() || current.usage == (agent.Usage{}) {
			continue
		}
		childSpend := measureSpend(current.choice, current.meter)
		if childSpend == nil {
			isPriced = false
			continue
		}
		spend += *childSpend
	}
	return spend, isPriced
}

func measureSpend(choice model.Choice, meter metrics.Meter) *float64 {
	spend, isPriced := meter.GetSpend()
	if !isPriced || !choice.Prices.IsKnown() {
		return nil
	}
	return &spend
}

func (self Snapshot) formatTitle() string {
	return subagentrecord.FormatTitle(self.Name, self.Alias)
}

func describe(snapshot Snapshot) string {
	result := snapshot.formatTitle() + ": " + string(snapshot.State)
	if snapshot.Failure != "" {
		result += " — " + snapshot.Failure
	}
	return result
}

func describeAll(snapshots []Snapshot) string {
	if len(snapshots) == 0 {
		return "no subagents"
	}
	lines := make([]string, len(snapshots))
	for index, snapshot := range snapshots {
		lines[index] = describe(snapshot)
	}
	return strings.Join(lines, "\n")
}

func (self *Manager) List() string { return describeAll(self.ListSnapshots()) }

func (self *Manager) DescribeStatus(names []string) (string, error) {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	names = self.resolveAll(names)
	if err := self.requireKnown(names); err != nil {
		return "", err
	}
	var lines []string
	for _, childName := range self.order {
		if len(names) == 0 || slices.Contains(names, childName) {
			lines = append(lines, self.statusOf(self.children[childName]))
		}
	}
	if len(lines) == 0 {
		return "no subagents", nil
	}
	return strings.Join(lines, "\n"), nil
}

func (self *child) getModelName() string {
	if self.selection.Model != "" {
		return self.selection.String()
	}
	if self.choice.ID != "" {
		return self.choice.Provider + "/" + self.choice.ID
	}
	return ""
}

func (self *Manager) CollectOutput(names []string) (string, error) {
	snapshots, err := self.collectSnapshots(names)
	if err != nil {
		return "", err
	}
	var lines []string
	for _, snapshot := range snapshots {
		heading := describe(snapshot) + self.FormatScratchNote(snapshot.Name)
		if !snapshot.State.IsLive() {
			if attestation := self.formatAttestation(snapshot.Name); attestation != "" {
				heading += "\n" + attestation
			}
			heading += "\njournal: " + self.options.JournalPath(snapshot.Name)
		}
		lines = append(lines, heading+"\n"+snapshot.Answer)
	}
	return strings.Join(lines, "\n"), nil
}

func (self *Manager) Stop(names []string) (string, error) {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	names = self.resolveAll(names)
	if err := self.requireKnown(names); err != nil {
		return "", err
	}
	stoppedNames := self.stopLocked(names, "parent stopped it")
	if len(stoppedNames) == 0 && len(names) == 0 {
		return "", errors.New("no subagent is running")
	}
	if len(stoppedNames) == 0 {
		return "", errors.New("none of the named subagents is running")
	}
	return "stopping " + strings.Join(stoppedNames, ", "), nil
}

func (self *Manager) StopLosing(withdrawnCaps caps.Set) []string {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	reason := subagentrecord.FormatWithdrawal(withdrawnCaps)
	if reason == "" {
		return nil
	}
	var holders []string
	for _, childName := range self.order {
		if withdrawnCaps.Has(caps.Subagents) || self.children[childName].caps.Has(caps.Shell) {
			holders = append(holders, childName)
		}
	}
	if len(holders) == 0 {
		return nil
	}
	return self.stopLocked(holders, reason)
}

func (self *Manager) Close() {
	self.closeOnce.Do(func() {
		self.launchMutex.Lock()
		self.mutex.Lock()
		self.closed = true
		for _, current := range self.children {
			if current.State.IsLive() {
				current.cancel()
			}
		}
		self.mutex.Unlock()
		self.launchMutex.Unlock()
		self.workers.Wait()
		close(self.events)
		_ = self.scratchRoot.Close()
	})
}

func (self *Manager) selectModels(tasks []subagent.Task) ([]ChildModel, error) {
	self.mutex.Lock()
	models := self.catalogue.Models
	self.mutex.Unlock()
	if len(models) == 0 {
		return nil, errors.New(noEligibleModelsError)
	}
	selectedModels := make([]ChildModel, len(tasks))
	for index, task := range tasks {
		candidate := slices.IndexFunc(models, func(candidate ChildModel) bool {
			return candidate.formatTitle() == task.Model
		})
		if candidate < 0 {
			return nil, fmt.Errorf("subagents[%d].model %q is not listed; copy one of these selections exactly:\n\n%s", index, task.Model, describeSelections(models))
		}
		selectedModels[index] = models[candidate]
	}
	return selectedModels, nil
}

func (self *Manager) reserveMembers(lines []ChildModel) ([]ChildModel, error) {
	models := make([]ChildModel, len(lines))
	for index, line := range lines {
		if line.Label == "" {
			models[index] = line
			continue
		}
		member := line.Members[0]
		if self.options.ReserveMember != nil {
			var err error
			member, err = self.options.ReserveMember(line.Label, line.Members)
			if err != nil {
				return nil, err
			}
		}
		models[index] = ChildModel{
			Choice:       member.Choice,
			Selection:    member.Selection,
			Label:        line.Label,
			SystemPrompt: line.SystemPrompt,
		}
	}
	return models, nil
}

func withDefaultConcurrency(catalogue Catalogue) Catalogue {
	if catalogue.Concurrency <= 0 {
		catalogue.Concurrency = defaultConcurrency
	}
	return catalogue
}

func (self *Manager) restoreStart(event agent.Event) {
	if self.children[event.Subagent] != nil {
		return
	}
	origin, _ := subagentrecord.DecodeOrigin(event)
	self.children[event.Subagent] = &child{
		choice:    origin.Choice,
		label:     origin.Label,
		selection: self.readStoredSelection(event.Subagent, event.ID),
		Name:      event.Subagent,
		Alias:     origin.Alias,
		Task:      event.Text,
		Intent:    origin.Intent,
		Workspace: origin.Workspace,
		SessionID: event.ID,
		State:     subagentrecord.Running,
		over:      buildClosedChannel(),
	}
	self.order = append(self.order, event.Subagent)
}

func (self *Manager) readStoredSelection(name string, sessionID string) model.Selection {
	head, err := store.ReadHead(self.options.Directory, name)
	if err != nil || head.ID != sessionID {
		return model.Selection{}
	}
	return buildRecordedSelection(head.Meta)
}

func (self *Manager) buildChildMeta(workspace string, childModel ChildModel) store.Meta {
	meta := self.options.Meta
	meta.WorkspaceDir = workspace
	meta.Provider = childModel.Selection.Provider
	meta.Model = childModel.Selection.Model
	meta.Effort = childModel.Selection.Effort
	meta.IsFast = childModel.Selection.IsFast
	if childModel.Choice.ID != "" {
		choice := childModel.Choice
		meta.ModelChoice = &choice
	}
	return meta
}

func (self *Manager) countLive() int {
	count := 0
	for _, current := range self.children {
		if current.State.IsLive() {
			count++
		}
	}
	return count
}

func (self *Manager) stopLocked(names []string, reason string) []string {
	var stoppedNames []string
	for _, childName := range self.order {
		current := self.children[childName]
		if len(names) > 0 && !slices.Contains(names, current.Name) {
			continue
		}
		if current.State == subagentrecord.Running {
			current.State = subagentrecord.Stopping
			current.stopReason = reason
			current.cancel()
			stoppedNames = append(stoppedNames, current.Name)
		}
	}
	return stoppedNames
}

func (self *Manager) run(ctx context.Context, current *child, writer *store.Writer, storedSession *store.Session, sharedPrompt string, message string) {
	defer self.workers.Done()
	defer current.cancel()
	answer, err := self.converse(ctx, current, writer, storedSession, sharedPrompt, message)
	state, failure := self.resolveOutcome(ctx, current, err)
	self.recordOutcome(writer, current, state, failure)
	_ = writer.Close()

	self.eventMutex.Lock()
	self.mutex.Lock()
	current.inbox = nil
	usage := current.usage
	spend := measureSpend(current.choice, current.meter)
	endedAt := self.options.Now()
	timeTaken := endedAt.Sub(current.StartedAt)
	self.mutex.Unlock()
	self.events <- subagentrecord.BuildFinishedEvent(current.Name, state, answer, failure, subagentrecord.Outcome{Usage: &usage, Spend: spend, TimeTaken: timeTaken})
	self.eventMutex.Unlock()

	self.mutex.Lock()
	current.State = state
	current.prose.Reset()
	current.Answer = answer
	current.Failure = subagentrecord.FailureOf(agent.Event{Failure: failure})
	current.EndedAt = endedAt
	close(current.over)
	self.mutex.Unlock()
}

func (self *Manager) converse(ctx context.Context, current *child, writer *store.Writer, storedSession *store.Session, sharedPrompt string, message string) (string, error) {
	scratchRoot, err := self.openChildScratch(current.Name)
	if err != nil {
		return "", err
	}
	defer func() { _ = scratchRoot.Close() }()
	systemPrompt := ""
	var frozenTools []store.ToolDefinition
	var history []agent.Event
	if storedSession != nil {
		systemPrompt = storedSession.Meta.SystemPrompt
		frozenTools = storedSession.Meta.ToolDefinitions
		history = storedSession.Events
	}
	worker, err := self.options.Factory(ctx, Child{
		Name:            current.Name,
		FrozenTools:     frozenTools,
		History:         history,
		Choice:          current.choice,
		Selection:       current.selection,
		Workspace:       current.Workspace,
		Caps:            current.caps,
		Directory:       session.BuildDir(self.options.Directory, current.Name),
		Scratch:         filepath.Join(self.options.Scratch, ScratchName, current.Name),
		ScratchRoot:     scratchRoot,
		SharedPrompt:    sharedPrompt,
		ModelPrompt:     current.modelPrompt,
		SystemPrompt:    systemPrompt,
		Observer:        writer.GetObserver(),
		EnsurePersisted: writer.EnsurePersisted,
		MessageParent: func(_ context.Context, message string) error {
			return self.messageParent(current, message)
		},
	})
	if err != nil {
		return "", err
	}
	defer worker.Close()

	recorder := record.New(writer)
	prepare := self.begin
	if storedSession != nil {
		prepare = resume
	}
	if err := prepare(worker, writer, recorder, current, storedSession); err != nil {
		return "", err
	}

	startedAt := time.Now()
	self.mutex.Lock()
	inbox := current.inbox
	self.mutex.Unlock()
	var runEvents []agent.Event
	var streamError error
	for {
		self.resetLiveActivity(current)
		for update, failure := range worker.Agent.Stream(ctx, message, inbox) {
			if failure != nil {
				streamError = failure
				break
			}
			if update.Event == nil {
				self.markActivity(current, update)
				continue
			}
			runEvents = append(runEvents, *update.Event)
			if err := self.recordUpdate(current, update, recorder); err != nil {
				return findRunAnswer(runEvents), err
			}
		}
		if streamError != nil || ctx.Err() != nil {
			break
		}
		queuedMessage, isQueued := self.takeQueued(current)
		if !isQueued {
			break
		}
		if streamError = self.refuseFollowUp(current); streamError != nil {
			break
		}
		message = queuedMessage
	}
	if ctx.Err() != nil {
		worker.Agent.AddNotes([]agent.Note{{Kind: agent.InterruptionNote, Text: self.formatInterruptionNote(ctx, current)}})
	}
	if items, err := worker.Agent.Dump(); err == nil {
		if err := recorder.StoreItems(items); err == nil {
			_ = recorder.CompleteTurn(session.TurnSummary{Took: time.Since(startedAt)})
		}
	}
	return findRunAnswer(runEvents), streamError
}

const (
	ActivityFlash     = time.Second
	activityPause     = time.Second
	liveActivityBytes = 8 << 10
	statusOutputBytes = 2 << 10
	statusOutputLines = 5
)

func (self *Manager) recordUpdate(current *child, update agent.Update, recorder *record.Recorder) error {
	current.conversationMutex.Lock()
	defer current.conversationMutex.Unlock()
	self.markActivity(current, update)
	self.count(current, *update.Event)
	return recorder.RecordEvent(*update.Event)
}

func (self *Manager) resetLiveActivity(current *child) {
	self.mutex.Lock()
	current.activityKind = ""
	current.liveActivity = ""
	current.prose.Reset()
	self.mutex.Unlock()
}

func (self *Manager) markActivity(current *child, update agent.Update) {
	self.mutex.Lock()
	captureLiveActivity(current, update)
	if (update.Delta == nil || update.Delta.Text == "") &&
		(update.Event == nil || update.Event.Kind != agent.ToolCallRequestEvent &&
			update.Event.Kind != agent.ModelMessageEvent && update.Event.Kind != agent.ModelReasoningEvent) {
		self.mutex.Unlock()
		return
	}
	now := self.options.Now()
	if now.Before(current.ActivityAt.Add(ActivityFlash + activityPause)) {
		self.mutex.Unlock()
		return
	}
	current.ActivityAt = now
	self.mutex.Unlock()
	select {
	case self.activity <- struct{}{}:
	default:
	}
}

func captureLiveActivity(current *child, update agent.Update) {
	if update.Delta != nil && update.Delta.Text != "" &&
		(update.Delta.Kind == agent.ModelMessageEvent || update.Delta.Kind == agent.ModelReasoningEvent) {
		if current.proseKind != update.Delta.Kind {
			current.prose.Reset()
			current.proseKind = update.Delta.Kind
		}
		current.prose.WriteString(update.Delta.Text)
		appendLiveActivity(current, update.Delta.Kind, update.Delta.Text, false)
	}
	if update.Event == nil {
		return
	}
	current.prose.Reset()
	if text := formatLiveEvent(*update.Event); text != "" {
		appendLiveActivity(current, update.Event.Kind, text, true)
	}
}

func appendLiveActivity(current *child, kind agent.Kind, text string, isNewBlock bool) {
	if isNewBlock || current.activityKind != kind {
		text = strings.Trim(text, "\n")
		if text == "" {
			return
		}
		if current.liveActivity != "" && !strings.HasSuffix(current.liveActivity, "\n") {
			text = "\n" + text
		}
	}
	current.activityKind = kind
	current.liveActivity = appendByteTail(current.liveActivity, text, liveActivityBytes)
}

func formatLiveEvent(event agent.Event) string {
	switch event.Kind { //nolint:exhaustive // Every other kind has no live activity.
	case agent.ToolCallRequestEvent:
		detail := event.Intent
		if detail == "" {
			detail = event.Subject
		}
		if detail == "" {
			detail = event.Arguments
		}
		return formatActivityLine("calling "+formatActivityToolName(event.Name), detail)
	case agent.ToolCallResultEvent:
		return formatLiveToolResult(event)
	case agent.RetryingEvent:
		return agent.FailurePartsOf(event).After("retry")
	case agent.FailureEvent:
		return agent.FailurePartsOf(event).After("error")
	case agent.InterruptionEvent:
		return formatActivityLine("interrupted", event.Text)
	default:
		return ""
	}
}

func formatLiveToolResult(event agent.Event) string {
	name := formatActivityToolName(event.Name)
	if event.Failure != nil {
		return formatActivityLine("error from "+name, agent.FormatFailure(event))
	}
	switch event.Status {
	case agent.SuccessStatus:
		return name + " completed"
	case agent.ErrorStatus:
		return formatActivityLine("error from "+name, event.Text)
	case agent.CancelledStatus:
		return formatActivityLine(name+" cancelled", event.Text)
	case agent.WarningStatus:
		return formatActivityLine("warning from "+name, event.Text)
	case agent.InfoStatus:
		return formatActivityLine("update from "+name, event.Text)
	default:
		return formatActivityLine("result from "+name, event.Text)
	}
}

func formatActivityToolName(name string) string {
	if name == "" {
		return "tool"
	}
	return name
}

func formatActivityLine(label string, detail string) string {
	if detail == "" {
		return label
	}
	return label + ": " + detail
}

func appendByteTail(text string, addition string, limit int) string {
	text += addition
	if len(text) <= limit {
		return text
	}
	start := len(text) - limit
	for start < len(text) && !utf8.RuneStart(text[start]) {
		start++
	}
	return text[start:]
}

func (self *Manager) count(current *child, event agent.Event) {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	if subagentrecord.IsCounted(event) {
		subagentrecord.AddUsage(&current.usage, *event.Usage)
		current.meter.Charge(*event.Usage)
	}
	if event.Kind == agent.ToolCallRequestEvent {
		current.toolCalls++
		if event.Intent != "" {
			current.lastIntent = event.Intent
		}
	}
}

func (self *Manager) openChildScratch(name string) (*os.Root, error) {
	if err := self.scratchRoot.Mkdir(name, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	return self.scratchRoot.OpenRoot(name)
}

func (self *Manager) resolveOutcome(ctx context.Context, current *child, err error) (subagentrecord.State, *agent.Failure) {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return subagentrecord.Failed, subagentrecord.BuildFailure("ran longer than " + maxChildLife.String())
	case ctx.Err() != nil && current.State == subagentrecord.Stopping:
		return subagentrecord.Stopped, nil
	case ctx.Err() != nil && self.closed:
		return subagentrecord.Ended, subagentrecord.BuildFailure("parent session closed")
	case ctx.Err() != nil:
		return subagentrecord.Stopped, nil
	case err != nil:
		return subagentrecord.Failed, agent.BuildFailure(err)
	}
	return subagentrecord.Done, nil
}

func (self *Manager) recordOutcome(writer *store.Writer, current *child, state subagentrecord.State, failure *agent.Failure) {
	switch state {
	case subagentrecord.Failed:
		_ = writer.RecordEvent(agent.Event{Kind: agent.FailureEvent, Failure: failure})
	case subagentrecord.Stopped:
		self.mutex.Lock()
		reason := current.stopReason
		self.mutex.Unlock()
		_ = writer.RecordEvent(agent.Event{Kind: agent.InterruptionEvent, Text: reason})
	case subagentrecord.Ended:
		_ = writer.RecordEvent(interrupt.BuildEvent(interrupt.SessionClose))
	case subagentrecord.Running, subagentrecord.Stopping, subagentrecord.Done:
	}
}

func (self *Manager) resolve(name string) string {
	if self.children[name] != nil {
		return name
	}
	for _, childName := range self.order {
		if alias := self.children[childName].Alias; alias != "" && alias == name {
			return childName
		}
	}
	return name
}

func (self *Manager) resolveAll(names []string) []string {
	if len(names) == 0 {
		return names
	}
	childNames := make([]string, 0, len(names))
	for _, name := range names {
		childNames = append(childNames, self.resolve(name))
	}
	return childNames
}

func (self *Manager) listTakenNames() []string {
	names := slices.Clone(self.order)
	for _, childName := range self.order {
		if alias := self.children[childName].Alias; alias != "" {
			names = append(names, alias)
		}
	}
	return names
}

func (self *Manager) refuseTakenAliases(tasks []subagent.Task) error {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	storedNames, _ := session.ListStoredNames(self.options.Directory)
	seen := make(map[string]int, len(tasks))
	for index, task := range tasks {
		if task.Alias == "" {
			continue
		}
		if self.children[self.resolve(task.Alias)] != nil || slices.Contains(storedNames, task.Alias) {
			return fmt.Errorf("subagents[%d].name %q is already taken in this session; choose another or leave it out", index, task.Alias)
		}
		if previous, isDuplicate := seen[task.Alias]; isDuplicate {
			return fmt.Errorf("subagents[%d].name %q is already taken by subagents[%d] in this call; choose another or leave it out", index, task.Alias, previous)
		}
		seen[task.Alias] = index
	}
	return nil
}

func (self *Manager) requireKnown(names []string) error {
	for _, name := range names {
		if self.children[name] == nil {
			return fmt.Errorf("no subagent named %s", name)
		}
	}
	return nil
}

func (self *Manager) collectSnapshots(names []string) ([]Snapshot, error) {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	names = self.resolveAll(names)
	if err := self.requireKnown(names); err != nil {
		return nil, err
	}
	var found []Snapshot
	for _, childName := range self.order {
		current := self.children[childName]
		if len(names) == 0 || slices.Contains(names, current.Name) {
			found = append(found, current.Snapshot)
		}
	}
	return found, nil
}

func tellModeChange(worker *agent.Agent, recorder *record.Recorder, events []agent.Event, currentCaps caps.Set) error {
	lastCaps, isRecorded := caps.FindLastRecordedMode(events)
	if isRecorded && lastCaps == currentCaps {
		return nil
	}
	event := caps.BuildModeToggleEvent(lastCaps^currentCaps, currentCaps)
	if !isRecorded {
		event = caps.BuildModeEvent(currentCaps)
	}
	if notices, isSaid := caps.FormatModeNotices(event); isSaid {
		worker.AddNotes([]agent.Note{{Kind: agent.EnvironmentNote, Text: strings.Join(notices, "\n")}})
	}
	return recorder.RecordEvent(event)
}

func (self *Manager) begin(worker Worker, writer *store.Writer, recorder *record.Recorder, current *child, _ *store.Session) error {
	meta := self.buildChildMeta(current.Workspace, ChildModel{Choice: current.choice, Selection: current.selection})
	meta.SystemPrompt = worker.SystemPrompt
	meta.ToolDefinitions = store.FreezeTools(worker.Tools)
	for _, offeredTool := range worker.Tools {
		meta.Tools = append(meta.Tools, offeredTool.GetName())
	}
	if err := writer.SetMeta(meta); err != nil {
		return err
	}
	return recorder.RecordEvent(caps.BuildModeEvent(current.caps))
}

func resume(worker Worker, _ *store.Writer, recorder *record.Recorder, current *child, storedSession *store.Session) error {
	if err := worker.Agent.RestoreState(storedSession.Events); err != nil {
		return err
	}
	if err := worker.Agent.Load(storedSession.Items); err != nil {
		return err
	}
	recorder.Resume(len(storedSession.Items))
	for _, change := range worker.Changes {
		if notices, isSaid := toolset.FormatAvailabilityNotices(change); isSaid {
			worker.Agent.AddNotes([]agent.Note{{Kind: agent.EnvironmentNote, Text: strings.Join(notices, "\n")}})
		}
		if err := recorder.RecordEvent(change); err != nil {
			return err
		}
	}
	return tellModeChange(worker.Agent, recorder, storedSession.Events, current.caps)
}

func (self *Manager) refuseSend(name string, current *child) error {
	switch {
	case self.closed:
		return errors.New("subagent manager is closed")
	case current == nil:
		return fmt.Errorf("no subagent named %s", name)
	case current.State == subagentrecord.Stopping:
		return fmt.Errorf("%s is stopping, so it cannot take a message", name)
	case current.State.IsLive():
		return fmt.Errorf("%s is still running; wait for it before sending it anything", name)
	case self.countLive()+1 > self.catalogue.Concurrency:
		return fmt.Errorf("at most %d subagents may run at once", self.catalogue.Concurrency)
	}
	return nil
}

func (self *Manager) refuseFollowUp(current *child) error {
	if self.options.RevalidateWorkspace == nil {
		return nil
	}
	if err := self.options.RevalidateWorkspace(current.Workspace); err != nil {
		return fmt.Errorf("%s cannot take a follow-up: %w", current.Name, err)
	}
	return nil
}

func (self *Manager) prepare(ctx context.Context, current *child) context.Context {
	childContext, cancel := context.WithTimeout(context.WithoutCancel(ctx), maxChildLife)
	current.cancel = cancel
	current.over = make(chan struct{})
	current.inbox = &agent.Interjections{}
	current.caps = self.options.Caps()
	return childContext
}

func (self *Manager) launch(
	childContext context.Context,
	current *child,
	writer *store.Writer,
	storedSession *store.Session,
	sharedPrompt string,
	message string,
) {
	self.workers.Add(1)
	go self.run(childContext, current, writer, storedSession, sharedPrompt, message)
}

func (self *Manager) pickName(siblings []string) (string, error) {
	siblings = slices.Clone(siblings)
	if storedNames, err := session.ListStoredNames(self.options.Directory); err == nil {
		siblings = append(siblings, storedNames...)
	}
	return session.PickChildName(self.options.Parent, siblings, self.options.PickName)
}

func (self *Manager) formatInterruptionNote(ctx context.Context, current *child) string {
	state, _ := self.resolveOutcome(ctx, current, nil)
	self.mutex.Lock()
	reason := current.stopReason
	self.mutex.Unlock()
	switch state {
	case subagentrecord.Ended:
		reason = "parent session closed"
	case subagentrecord.Failed:
		reason = "ran longer than " + util.FormatCompactDuration(maxChildLife)
	case subagentrecord.Running, subagentrecord.Stopping, subagentrecord.Stopped, subagentrecord.Done:
	}
	if reason == "" {
		return "Turn stopped."
	}
	return "Turn stopped (" + reason + ")."
}

func buildRecordedSelection(meta store.Meta) model.Selection {
	return model.Selection{Provider: meta.Provider, Model: meta.Model, Effort: meta.Effort, IsFast: meta.IsFast}
}

func (self *Manager) queue(name string, message string) (bool, <-chan struct{}) {
	self.eventMutex.Lock()
	defer self.eventMutex.Unlock()
	self.mutex.Lock()
	current := self.children[name]
	if self.closed || current == nil || current.State != subagentrecord.Running {
		self.mutex.Unlock()
		return false, nil
	}
	if current.inbox == nil {
		self.mutex.Unlock()
		return false, current.over
	}
	current.inbox.Add(message)
	self.mutex.Unlock()
	self.events <- subagentrecord.BuildSentEvent(name, message)
	return true, nil
}

func (self *Manager) messageParent(current *child, message string) error {
	self.eventMutex.Lock()
	defer self.eventMutex.Unlock()
	self.mutex.Lock()
	isRunning := !self.closed && current.State == subagentrecord.Running
	self.mutex.Unlock()
	if !isRunning {
		return errors.New("you are being stopped, so your parent cannot take a message")
	}
	self.events <- subagentrecord.BuildReceivedEvent(current.Name, message)
	return nil
}

func (self *Manager) takeQueued(current *child) (string, bool) {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	message, isQueued := current.inbox.Take()
	if !isQueued {
		current.inbox = nil
	}
	return message, isQueued
}

func (self *Manager) statusOf(current *child) string {
	var parts []string
	if !current.StartedAt.IsZero() {
		endedAt := current.EndedAt
		if current.State.IsLive() || endedAt.IsZero() {
			endedAt = self.options.Now()
		}
		parts = append(parts, util.FormatDuration(endedAt.Sub(current.StartedAt)))
	}
	if current.label != "" {
		parts = append(parts, "as "+current.label)
	} else if modelName := current.getModelName(); modelName != "" {
		parts = append(parts, "on "+modelName)
	}
	if !current.StartedAt.IsZero() {
		parts = append(parts, util.Pluralise(current.toolCalls, "tool call"))
	}
	if usage := self.usageOf(current); usage != "" {
		parts = append(parts, usage)
	}
	if current.lastIntent != "" {
		parts = append(parts, "last: "+current.lastIntent)
	}
	status := describe(current.Snapshot)
	if len(parts) > 0 {
		status += " (" + strings.Join(parts, "; ") + ")"
	}
	if current.State.IsLive() {
		status += formatLiveActivityStatus(current.liveActivity)
	}
	return status
}

func formatLiveActivityStatus(activity string) string {
	activity = strings.Trim(activity, "\n")
	if strings.TrimSpace(activity) == "" {
		return ""
	}
	lines := strings.Split(activity, "\n")
	if len(lines) > statusOutputLines {
		lines = lines[len(lines)-statusOutputLines:]
	}
	activity = appendByteTail("", strings.Join(lines, "\n"), statusOutputBytes)
	return "\nrecent activity:\n  " + strings.ReplaceAll(activity, "\n", "\n  ")
}

func (self *Manager) usageOf(current *child) string {
	usage := current.usage
	if usage == (agent.Usage{}) {
		return ""
	}
	input := util.FormatTokens(usage.InputTokens) + " in"
	if usage.Cache != nil && usage.Cache.ReadTokens > 0 {
		input += " (" + util.FormatTokens(usage.Cache.ReadTokens) + " cached)"
	}
	return input + ", " + util.FormatTokens(usage.OutputTokens) + " out"
}

func (self *Manager) formatAttestation(name string) string {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	current := self.children[name]
	switch {
	case current == nil || current.caps == 0:
		return ""
	case current.caps.Has(caps.Shell):
		return "confinement: oh let it write only its own scratch and kept it off the network"
	}
	return "confinement: oh let it write nothing and kept it off the network"
}

func (self *Manager) formatRunningAgainstLimit() string {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	return fmt.Sprintf("%d/%d subagents running", self.countLive(), self.catalogue.Concurrency)
}
