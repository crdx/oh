package tasks

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"crdx.org/oh/internal/stop"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/internal/waiting"
	"crdx.org/oh/pkg/tool"
)

const (
	DefaultMaximumRunning = 16
	MaxQueued             = 64
	ForegroundLimit       = 5 * time.Second
	PublicationLimit      = 30 * time.Second
	ActivityFlash         = time.Second
	QuickRunLimit         = 2 * time.Second
	QuickRunsTolerated    = 3
	PreviousRunLimit      = 8
	FinishedTaskLimit     = 100
	activityPause         = time.Second
)

type State string

const (
	Queued   State = "queued"
	Running  State = "running"
	Stopping State = "stopping"
	Done     State = "done"
	Failed   State = "failed"
	TimedOut State = "timed_out"
	Stopped  State = "stopped"
)

func (self State) IsLive() bool {
	return self == Queued || self == Running || self == Stopping
}

func (self State) FormatSpoken() string {
	return strings.ReplaceAll(string(self), "_", " ")
}

var ErrClosed = errors.New("the task supervisor is closed")

var errSessionClosed = stop.BecauseOf("session closed", ErrClosed)

type RunOutcome struct {
	Run        int         `json:"run"`
	State      State       `json:"state"`
	Output     string      `json:"output"`
	Failure    string      `json:"failure"`
	Invocation *Invocation `json:"invocation,omitempty"`
	StartedAt  time.Time   `json:"started_at,omitzero"`
	EndedAt    time.Time   `json:"ended_at,omitzero"`
}

type Invocation struct {
	Arguments    string `json:"arguments"`
	ForwardPort  uint16 `json:"forward_port,omitempty"`
	IsRespawning bool   `json:"respawn,omitempty"`
}

type Snapshot struct {
	Invocation            *Invocation   `json:"invocation,omitempty"`
	Previous              []RunOutcome  `json:"previous,omitempty"`
	ID                    string        `json:"id"`
	ToolName              string        `json:"tool_name"`
	Run                   int           `json:"run"`
	IsRespawning          bool          `json:"is_respawning"`
	IsRespawnLimitReached bool          `json:"respawn_limit_reached,omitempty"`
	State                 State         `json:"state"`
	StartedAt             time.Time     `json:"started_at"`
	EndedAt               time.Time     `json:"ended_at"`
	QuestionWait          time.Duration `json:"question_wait,omitempty"`
	IsWaitingForUser      bool          `json:"-"`
	ActivityAt            time.Time     `json:"-"`
	Output                string        `json:"output"`
	Failure               string        `json:"failure"`
}

func (self Snapshot) MeasureActiveDuration(now time.Time) time.Duration {
	if self.StartedAt.IsZero() {
		return 0
	}
	if !self.EndedAt.IsZero() {
		now = self.EndedAt
	}
	return max(now.Sub(self.StartedAt)-self.QuestionWait, 0)
}

func (self Snapshot) HasGeneratedToolName() bool {
	if self.ToolName == "" || generateName(self.ToolName) != self.ToolName {
		return false
	}
	suffix, hasPrefix := strings.CutPrefix(self.ID, self.ToolName+"-")
	if !hasPrefix {
		return false
	}
	number, err := strconv.Atoi(suffix)
	return err == nil && number > 0 && strconv.Itoa(number) == suffix
}

func FormatRespawnLimitReason() string {
	return fmt.Sprintf("respawning stopped after %d runs in a row each ended within %s", QuickRunsTolerated, QuickRunLimit)
}

type Conclusion struct {
	Snapshot       Snapshot
	Result         tool.ToolCallResult
	Failure        error
	IsFinal        bool
	IsSilent       bool
	IsSessionEnded bool
}

type Execution func(context.Context) (tool.ToolCallResult, error)

type PolicySource func() (any, error)

type executionContextSource interface {
	ForExecution(ctx context.Context) context.Context
}

type entry struct {
	snapshot          Snapshot
	result            tool.ToolCallResult
	failure           error
	over              chan struct{}
	startSignal       chan struct{}
	cancel            context.CancelCauseFunc
	isDetached        bool
	isRespawning      bool
	isStopped         bool
	quickRuns         int
	runClock          activeClock
	slotWait          *slotWait
	clock             activeClock
	users             int
	policy            any
	output            *tool.OutputBuffer
	publish           Publication
	publication       string
	publicationSignal chan struct{}
	isRestarting      bool
	isDiscarding      bool
	restartCancel     context.CancelCauseFunc
	restartDone       <-chan struct{}
	runLimit          time.Duration
}

type Manager struct {
	mutex           sync.Mutex
	entries         map[string]*entry
	nextIDs         map[string]int
	order           []string
	conclusions     []Conclusion
	changes         chan struct{}
	activity        chan struct{}
	slotChanges     chan struct{}
	runningCount    int
	maximumRunning  int
	done            <-chan struct{}
	cancel          context.CancelFunc
	workers         sync.WaitGroup
	isClosed        bool
	preparations    map[string]Preparation
	now             func() time.Time
	foregroundLimit time.Duration
	detachesOnStop  func(error) bool
}

func New(ctx context.Context) *Manager {
	return NewWithMaximumRunning(ctx, DefaultMaximumRunning)
}

func NewWithMaximumRunning(ctx context.Context, maximumRunning int) *Manager {
	if maximumRunning < 1 {
		maximumRunning = DefaultMaximumRunning
	}
	sessionContext, cancel := context.WithCancel(ctx)
	return &Manager{
		entries:         make(map[string]*entry),
		changes:         make(chan struct{}, 1),
		activity:        make(chan struct{}, 1),
		slotChanges:     make(chan struct{}),
		maximumRunning:  maximumRunning,
		done:            sessionContext.Done(),
		cancel:          cancel,
		now:             time.Now,
		foregroundLimit: ForegroundLimit,
	}
}

func (self *Manager) SetForegroundLimit(limit time.Duration) {
	if limit <= 0 {
		return
	}
	self.mutex.Lock()
	defer self.mutex.Unlock()
	self.foregroundLimit = limit
}

func (self *Manager) GetForegroundLimit() time.Duration {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	return self.foregroundLimit
}

func (self *Manager) SetDetachesOnStop(detaches func(cause error) bool) {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	self.detachesOnStop = detaches
}

func (self *Manager) GetChanges() <-chan struct{}  { return self.changes }
func (self *Manager) GetActivity() <-chan struct{} { return self.activity }

func (self *Manager) Start(
	ctx context.Context,
	id string,
	toolName string,
	isDetached bool,
	isRespawning bool,
	execute Execution,
	policy any,
	options ...StartOptions,
) (Snapshot, error) {
	if len(options) > 1 {
		return Snapshot{}, errors.New("only one task start option is permitted")
	}
	var settings StartOptions
	if len(options) == 1 {
		settings = options[0]
	}
	self.mutex.Lock()
	defer self.mutex.Unlock()
	return self.startLocked(ctx, id, toolName, isDetached, isRespawning, execute, policy, settings)
}

func (self *Manager) WaitOrDetach(ctx context.Context, id string) (Conclusion, bool, error) {
	self.mutex.Lock()
	current := self.entries[id]
	if current == nil {
		self.mutex.Unlock()
		return Conclusion{}, false, fmt.Errorf("there is no task named %s", id)
	}
	if current.isDiscarding {
		self.mutex.Unlock()
		return Conclusion{}, false, fmt.Errorf("task %s is being discarded", id)
	}
	current.users++
	defer self.release(current)
	startSignal := current.startSignal
	over := current.over
	isDetached := current.isDetached
	foregroundLimit := self.foregroundLimit
	self.mutex.Unlock()
	if err := ctx.Err(); err != nil {
		if isDetached {
			_ = self.Stop(id, getStopReason(ctx))
			return Conclusion{}, false, err
		}
		return self.detachOrCancel(ctx, current)
	}
	if isDetached {
		return self.detach(current), true, nil
	}
	queueTimer := time.NewTimer(foregroundLimit)
	defer queueTimer.Stop()
	select {
	case <-startSignal:
	case <-over:
		return self.getResult(current)
	case <-ctx.Done():
		return self.detachOrCancel(ctx, current)
	case <-queueTimer.C:
		self.mutex.Lock()
		if current.snapshot.State == Queued {
			conclusion := self.detachLocked(current)
			self.mutex.Unlock()
			return conclusion, true, nil
		}
		self.mutex.Unlock()
		select {
		case <-startSignal:
		case <-over:
			return self.getResult(current)
		case <-ctx.Done():
			return self.detachOrCancel(ctx, current)
		}
	}
	self.mutex.Lock()
	clock := current.clock.withoutSlotWait()
	self.mutex.Unlock()
	if !hasActiveTimeExpired(ctx, clock, foregroundLimit, over) {
		if err := ctx.Err(); err != nil {
			return self.detachOrCancel(ctx, current)
		}
		return self.getResult(current)
	}
	self.mutex.Lock()
	if current.snapshot.State == Done || current.snapshot.State == Failed || current.snapshot.State == TimedOut || current.snapshot.State == Stopped {
		self.mutex.Unlock()
		return self.getResult(current)
	}
	conclusion := self.detachLocked(current)
	self.mutex.Unlock()
	return conclusion, true, nil
}

func (self *Manager) Drain() []Conclusion {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	conclusions := slices.Clone(self.conclusions)
	self.conclusions = nil
	return conclusions
}

func (self *Manager) GetStatus(id string) (Snapshot, error) {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	current := self.entries[id]
	if current == nil {
		return Snapshot{}, fmt.Errorf("there is no task named %s", id)
	}
	return addWaitToSnapshot(current, cloneSnapshot(current.snapshot)), nil
}

func (self *Manager) List() []Snapshot {
	return self.list(false)
}

func (self *Manager) ListAll() []Snapshot {
	return self.list(true)
}

func (self *Manager) ListRecent(endedSince time.Time) []Snapshot {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	var snapshots []Snapshot
	for _, id := range self.order {
		current := self.entries[id]
		if !current.isDetached {
			continue
		}
		if current.snapshot.State.IsLive() || !current.snapshot.EndedAt.Before(endedSince) {
			snapshots = append(snapshots, addWaitToSnapshot(current, cloneSnapshot(current.snapshot)))
		}
	}
	return snapshots
}

func (self *Manager) HasLive() bool {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	for _, current := range self.entries {
		if current.snapshot.State.IsLive() {
			return true
		}
	}
	return false
}

func (self *Manager) StateOf(id string) State {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	if current := self.entries[id]; current != nil {
		return current.snapshot.State
	}
	return ""
}

func (self *Manager) GetOutput(id string) (Snapshot, error) {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	current := self.entries[id]
	if current == nil {
		return Snapshot{}, fmt.Errorf("there is no task named %s", id)
	}
	return addWaitToSnapshot(current, buildOutputSnapshot(current)), nil
}

func (self *Manager) Checkpoint() []Snapshot {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	snapshots := make([]Snapshot, 0, len(self.order))
	for _, id := range self.order {
		if current := self.entries[id]; current.isDetached {
			snapshots = append(snapshots, buildOutputSnapshot(current))
		}
	}
	return snapshots
}

func (self *Manager) Hold(id string) (<-chan struct{}, func(), error) {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	current := self.entries[id]
	if current == nil {
		return nil, nil, fmt.Errorf("there is no task named %s", id)
	}
	if current.isDiscarding {
		return nil, nil, fmt.Errorf("task %s is being discarded", id)
	}
	current.users++
	return current.over, func() { self.release(current) }, nil
}

func (self *Manager) Stop(id string, reason string) error {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	current := self.entries[id]
	if current == nil {
		return fmt.Errorf("there is no task named %s", id)
	}
	self.stopLocked(current, stop.Because(reason))
	return nil
}

func (self *Manager) StopWhere(holds func(id string, policy any) bool, reason string) []string {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	names := make([]string, 0)
	for id, current := range self.entries {
		if current.snapshot.State != Running && current.snapshot.State != Queued && !current.isRestarting {
			continue
		}
		if holds(id, current.policy) && self.stopLocked(current, stop.Because(reason)) {
			names = append(names, id)
		}
	}
	slices.Sort(names)
	return names
}

func (self *Manager) Close() {
	self.mutex.Lock()
	self.isClosed = true
	self.cancel()
	for _, current := range self.entries {
		self.stopLocked(current, errSessionClosed)
	}
	self.mutex.Unlock()
	self.workers.Wait()
}

func (self *Manager) Restore(snapshots []Snapshot) []string {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	var taskNames []string
	for _, snapshot := range snapshots {
		if snapshot.ID == "" || self.entries[snapshot.ID] != nil {
			continue
		}
		if snapshot.State == Queued || snapshot.State == Running || snapshot.State == Stopping {
			taskNames = append(taskNames, snapshot.ID)
			snapshot.State = Stopped
			snapshot.IsRespawning = false
			snapshot.Failure = "the task did not carry over into this session"
		}
		over := make(chan struct{})
		close(over)
		current := &entry{snapshot: cloneSnapshot(snapshot), over: over, startSignal: over, isDetached: true}
		self.entries[snapshot.ID] = current
		self.order = append(self.order, snapshot.ID)
		self.reserveLocked(snapshot.ID)
	}
	return taskNames
}

func (self *Manager) Reserve(ids []string) {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	for _, id := range ids {
		self.reserveLocked(id)
	}
}

func (self *Manager) reserveLocked(id string) {
	separator := strings.LastIndexByte(id, '-')
	if separator < 1 {
		return
	}
	name := id[:separator]
	number, err := strconv.Atoi(id[separator+1:])
	if err != nil || number < 1 || ValidateName(name) != nil {
		return
	}
	if self.nextIDs == nil {
		self.nextIDs = make(map[string]int)
	}
	if number > self.nextIDs[name] {
		self.nextIDs[name] = number
	}
}

func (self *Manager) list(isForegroundIncluded bool) []Snapshot {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	snapshots := make([]Snapshot, 0, len(self.order))
	for _, id := range self.order {
		current := self.entries[id]
		if !isForegroundIncluded && !current.isDetached {
			continue
		}
		snapshots = append(snapshots, addWaitToSnapshot(current, cloneSnapshot(current.snapshot)))
	}
	return snapshots
}

func (self *Manager) startLocked(
	ctx context.Context,
	id string,
	toolName string,
	isDetached bool,
	isRespawning bool,
	execute Execution,
	policy any,
	options StartOptions,
) (Snapshot, error) {
	if isRespawning && !isDetached {
		return Snapshot{}, errors.New("respawn requires a background task")
	}
	if toolName == "" || execute == nil {
		return Snapshot{}, errors.New("tool name and execution are required")
	}
	if self.isClosed {
		return Snapshot{}, ErrClosed
	}
	select {
	case <-self.done:
		return Snapshot{}, ErrClosed
	default:
	}
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	if options.Name != "" {
		if err := ValidateName(options.Name); err != nil {
			return Snapshot{}, err
		}
		var err error
		id, options.replaces, err = self.claimName(options.Name, isDetached)
		if err != nil {
			return Snapshot{}, err
		}
	}
	if found := self.entries[id]; found != nil && found != options.replaces {
		return Snapshot{}, fmt.Errorf("task %s already exists", id)
	}
	if options.replaces != nil && self.entries[id] != options.replaces {
		return Snapshot{}, errors.New("the task changed while its restart was prepared")
	}
	if queueCount := self.countQueued(options.replaces); queueCount >= MaxQueued {
		return Snapshot{}, fmt.Errorf("%d tasks are queued already", MaxQueued)
	}
	if source, isSource := policy.(PolicySource); isSource {
		var err error
		policy, err = source()
		if err != nil {
			return Snapshot{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	if id == "" {
		id = self.allocateID(toolName)
	}
	callContext, cancel := context.WithCancelCause(context.WithoutCancel(waiting.EnsureTracked(ctx)))
	current := &entry{
		snapshot:          Snapshot{ID: id, ToolName: toolName, State: Queued, Run: 1, IsRespawning: isRespawning, Invocation: cloneInvocation(options.Invocation)},
		over:              make(chan struct{}),
		startSignal:       make(chan struct{}),
		cancel:            cancel,
		isDetached:        isDetached,
		isRespawning:      isRespawning,
		policy:            policy,
		slotWait:          &slotWait{},
		publish:           options.Publish,
		publicationSignal: make(chan struct{}),
		runLimit:          options.RunLimit,
	}
	current.output = self.buildOutput(current)
	self.entries[id] = current
	if options.replaces == nil {
		self.order = append(self.order, id)
	} else {
		current.snapshot.Run = options.replaces.snapshot.Run + 1
		current.snapshot.Previous = listPreviousRuns(options.replaces.snapshot)
	}
	self.workers.Add(1)
	go self.run(callContext, current, execute)
	self.onChange()
	return cloneSnapshot(current.snapshot), nil
}

func (self *Manager) onChange() {
	select {
	case self.changes <- struct{}{}:
	default:
	}
}

func (self *Manager) buildOutput(current *entry) *tool.OutputBuffer {
	return tool.NewOutputBuffer(func() { self.markActivity(current) })
}

func (self *Manager) markActivity(current *entry) {
	self.mutex.Lock()
	now := self.now()
	if now.Before(current.snapshot.ActivityAt.Add(ActivityFlash + activityPause)) {
		self.mutex.Unlock()
		return
	}
	current.snapshot.ActivityAt = now
	self.mutex.Unlock()
	select {
	case self.activity <- struct{}{}:
	default:
	}
}

func (self *Manager) run(ctx context.Context, current *entry, execute Execution) {
	defer self.workers.Done()
	if err := self.takeSlot(ctx); err != nil {
		self.finish(current, err)
		return
	}
	defer self.releaseSlot()

	self.mutex.Lock()
	select {
	case <-self.done:
		current.cancel(errSessionClosed)
	default:
	}
	if current.snapshot.State == Queued && ctx.Err() == nil && !self.isClosed {
		current.snapshot.State = Running
		current.clock = newRunClock(ctx, current.slotWait)
		current.snapshot.StartedAt = self.now()
		current.runClock = current.clock
		self.onChange()
	}
	isRunning := current.snapshot.State == Running
	self.mutex.Unlock()
	if isRunning {
		close(current.startSignal)
	}
	if !isRunning {
		self.finish(current, context.Cause(ctx))
		return
	}
	runContext, cancel := context.WithCancelCause(ctx)
	runFinished := make(chan struct{})
	if current.runLimit > 0 {
		go func() {
			if hasActiveTimeExpired(runContext, current.clock, current.runLimit, runFinished) {
				cancel(stop.BecauseOf(util.FormatCompactDuration(current.runLimit)+" time limit reached", context.DeadlineExceeded))
			}
		}()
	}
	stopSession := make(chan struct{})
	go func() {
		select {
		case <-self.done:
			cancel(errSessionClosed)
		case <-stopSession:
		}
	}()
	defer close(stopSession)
	defer close(runFinished)
	defer cancel(nil)
	for {
		if runContext.Err() != nil {
			self.finish(current, context.Cause(runContext))
			return
		}
		executionContext := tool.WithOutput(markManaged(runContext), current.output)
		executionContext = tool.WithQueue(executionContext, func() func() {
			return self.awaitSlot(runContext, current)
		})
		if current.publish != nil {
			executionContext = tool.WithLaunch(executionContext, func(ctx context.Context) error {
				return self.publish(ctx, current)
			})
		}
		if source, isSource := current.policy.(executionContextSource); isSource {
			executionContext = source.ForExecution(executionContext)
		}
		result, err := execute(executionContext)
		if cause := context.Cause(runContext); errors.Is(cause, context.DeadlineExceeded) && ctx.Err() == nil {
			err = cause
		}
		if !self.finishRun(executionContext, current, result, err, runContext.Err() == nil) {
			return
		}
	}
}

func (self *Manager) awaitSlot(ctx context.Context, current *entry) func() {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	if current.snapshot.State != Running {
		return func() {}
	}
	current.snapshot.State = Queued
	current.slotWait.begin()
	self.onChange()
	return func() {
		self.mutex.Lock()
		defer self.mutex.Unlock()
		current.slotWait.end()
		if current.snapshot.State == Queued && ctx.Err() == nil && !self.isClosed {
			current.snapshot.State = Running
			self.onChange()
		}
	}
}

func (self *Manager) finishRun(ctx context.Context, current *entry, result tool.ToolCallResult, err error, isRunning bool) bool {
	self.mutex.Lock()
	if result.Output == "" && current.output != nil {
		result.Output = current.output.Report()
	}
	current.result = result
	current.failure = err
	current.snapshot.EndedAt = self.now()
	current.snapshot.Output = result.Output
	current.snapshot.Failure = ""
	if err != nil {
		current.snapshot.Failure = err.Error()
		current.snapshot.State = Failed
		if errors.Is(err, context.DeadlineExceeded) {
			current.snapshot.State = TimedOut
		}
	} else {
		current.snapshot.State = Done
	}
	if current.isStopped || self.isClosed && err != nil {
		current.snapshot.State = Stopped
	}
	observation := current.runClock.observeWait()
	current.snapshot.QuestionWait = current.runClock.measureQuestionWait(observation)
	if current.runClock.measureElapsed(observation) < QuickRunLimit {
		current.quickRuns++
	} else {
		current.quickRuns = 0
	}
	isRespawnWanted := current.isRespawning && !current.isStopped && !self.isClosed && isRunning
	isRespawning := isRespawnWanted && current.quickRuns < QuickRunsTolerated
	isRespawnLimitReached := isRespawnWanted && !isRespawning
	if !isRespawning {
		current.snapshot.IsRespawning = false
	}
	current.snapshot.IsRespawnLimitReached = isRespawnLimitReached
	conclusion := Conclusion{
		Snapshot:       cloneSnapshot(current.snapshot),
		Result:         result,
		Failure:        err,
		IsFinal:        !isRespawning,
		IsSilent:       current.isStopped,
		IsSessionEnded: errors.Is(context.Cause(ctx), ErrClosed),
	}
	if current.isDetached {
		self.conclusions = append(self.conclusions, conclusion)
	}
	if isRespawning {
		current.snapshot.Previous = listPreviousRuns(current.snapshot)
		current.snapshot.Run++
		current.snapshot.State = Running
		current.snapshot.StartedAt = self.now()
		current.snapshot.EndedAt = time.Time{}
		current.snapshot.QuestionWait = 0
		current.snapshot.Output = ""
		current.snapshot.Failure = ""
		current.snapshot.ActivityAt = time.Time{}
		current.runClock = newRunClock(ctx, current.slotWait)
		current.output = self.buildOutput(current)
	} else {
		current.snapshot.IsRespawning = false
		self.trimFinished()
	}
	self.mutex.Unlock()
	if !isRespawning {
		close(current.over)
	}
	self.onChange()
	return isRespawning
}

func (self *Manager) finish(current *entry, err error) {
	result := tool.ToolCallResult{}
	self.mutex.Lock()
	current.result = result
	current.failure = err
	current.snapshot.EndedAt = self.now()
	current.snapshot.IsRespawning = false
	current.snapshot.Output = result.Output
	if err != nil {
		current.snapshot.Failure = err.Error()
		current.snapshot.State = Failed
		if errors.Is(err, context.DeadlineExceeded) {
			current.snapshot.State = TimedOut
		}
	} else {
		current.snapshot.State = Done
	}
	if current.isStopped || self.isClosed && err != nil {
		current.snapshot.State = Stopped
	}
	conclusion := Conclusion{Snapshot: cloneSnapshot(current.snapshot), Result: result, Failure: err, IsFinal: true, IsSilent: current.isStopped, IsSessionEnded: errors.Is(err, ErrClosed)}
	if current.isDetached {
		self.conclusions = append(self.conclusions, conclusion)
	}
	self.trimFinished()
	self.mutex.Unlock()
	close(current.over)
	self.onChange()
}

func (self *Manager) getResult(current *entry) (Conclusion, bool, error) {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	return Conclusion{Snapshot: cloneSnapshot(current.snapshot), Result: current.result, Failure: current.failure}, false, nil
}

func (self *Manager) detachOrCancel(ctx context.Context, current *entry) (Conclusion, bool, error) {
	self.mutex.Lock()
	detaches := self.detachesOnStop
	self.mutex.Unlock()
	if detaches == nil || !detaches(context.Cause(ctx)) {
		return self.cancelOrResult(current, ctx.Err())
	}
	self.mutex.Lock()
	if current.snapshot.State == Running {
		conclusion := self.detachLocked(current)
		self.mutex.Unlock()
		return conclusion, true, nil
	}
	self.mutex.Unlock()
	return self.cancelOrResult(current, ctx.Err())
}

func (self *Manager) cancelOrResult(current *entry, cause error) (Conclusion, bool, error) {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	if current.snapshot.State == Done || current.snapshot.State == Failed ||
		current.snapshot.State == TimedOut || current.snapshot.State == Stopped {
		return Conclusion{Snapshot: cloneSnapshot(current.snapshot), Result: current.result, Failure: current.failure}, false, nil
	}
	if current.snapshot.State == Queued || current.snapshot.State == Running {
		current.isStopped = true
		current.snapshot.State = Stopping
		current.cancel(cause)
	}
	return Conclusion{}, false, cause
}

func (self *Manager) release(current *entry) {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	current.users--
	self.trimFinished()
}

func (self *Manager) trimFinished() {
	finishedTasks := 0
	for _, id := range slices.Backward(slices.Clone(self.order)) {
		if current := self.entries[id]; !isLive(current.snapshot.State) && current.users == 0 && !current.isRestarting {
			if finishedTasks++; finishedTasks > FinishedTaskLimit {
				delete(self.entries, id)
				self.order = slices.DeleteFunc(self.order, func(other string) bool { return other == id })
			}
		}
	}
}

func getStopReason(ctx context.Context) string {
	if sentence := stop.GetSentence(ctx); sentence != "" {
		return sentence
	}
	return "request stopped"
}
