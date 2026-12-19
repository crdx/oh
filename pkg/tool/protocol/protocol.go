package protocol

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"crdx.org/oh/internal/priority"
	"crdx.org/oh/internal/stop"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/tool"
)

const (
	StopGrace        = 2 * time.Second
	StrayOutputGrace = time.Second
)

type Protocol interface {
	Run(ctx context.Context, call Call) (string, error)
}

type Call struct {
	Line        []string
	Arguments   tool.Arguments
	Directory   string
	Environment []string
	TimeLimit   time.Duration
	IsApproved  bool
	Form        func(ctx context.Context, form Form) (map[string]string, error)
}

type Process struct {
	Stdin     io.WriteCloser
	Stdout    *os.File
	command   *exec.Cmd
	group     int
	exits     chan error
	output    *tool.OutputBuffer
	logReader *os.File
	logEnd    chan struct{}
	clock     *clock
}

type Result struct {
	Exit         error
	Interruption error
	HasEscalated bool
	Output       string
}

func Launch(ctx context.Context, call Call, isConversation bool) (*Process, error) {
	//nolint:gosec // the person declared this executable themselves, and every argument is its own word
	command := exec.CommandContext(context.WithoutCancel(ctx), call.Line[0], call.Line[1:]...)
	command.Dir = call.Directory
	command.Env = call.Environment
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	logReader, logWriter, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	process := &Process{command: command, logReader: logReader, logEnd: make(chan struct{}), exits: make(chan error, 1)}
	command.Stderr = logWriter
	command.Stdout = logWriter
	var stdoutWriter *os.File
	if isConversation {
		if process.Stdin, err = command.StdinPipe(); err != nil {
			return nil, closeAll(err, logReader, logWriter)
		}
		if process.Stdout, stdoutWriter, err = os.Pipe(); err != nil {
			return nil, closeAll(err, logReader, logWriter)
		}
		command.Stdout = stdoutWriter
	}

	err = priority.Start(command)
	_ = logWriter.Close()
	if stdoutWriter != nil {
		_ = stdoutWriter.Close()
	}
	if err != nil {
		return nil, closeAll(err, logReader, process.Stdout)
	}

	process.group = -command.Process.Pid
	process.output = tool.LiveOutput(ctx)
	if process.output == nil {
		process.output = &tool.OutputBuffer{}
	}
	process.clock = newClock(call.TimeLimit, !tasks.Managed(ctx))
	go func() {
		defer close(process.logEnd)
		_, _ = io.Copy(process.output, logReader)
	}()
	go func() { process.exits <- command.Wait() }()
	return process, nil
}

func (self *Process) Pause(isPaused bool) {
	if isPaused {
		self.clock.pause()
	} else {
		self.clock.resume()
	}
}

func (self *Process) Wait(ctx context.Context, interrupt <-chan error) Result {
	defer self.clock.stop()
	var result Result
	select {
	case result.Exit = <-self.exits:
	case <-ctx.Done():
		result.Interruption = stop.Error(ctx, "the command")
	case <-self.clock.expired():
		result.Interruption = tool.CommandFailed(fmt.Sprintf(TimeLimitNote, self.clock.limit.String()))
	case result.Interruption = <-interrupt:
	}
	if result.Interruption != nil {
		result.Exit, result.HasEscalated = self.halt()
	}
	_ = syscall.Kill(self.group, syscall.SIGKILL)

	select {
	case <-self.logEnd:
	case <-time.After(StrayOutputGrace):
		_ = self.logReader.Close()
		<-self.logEnd
	}
	_ = self.logReader.Close()
	result.Output = strings.TrimRight(self.output.Report(), "\n")
	return result
}

func (self *Process) halt() (error, bool) {
	if self.Stdin != nil {
		_ = self.Stdin.Close()
	}
	_ = syscall.Kill(self.group, syscall.SIGTERM)
	select {
	case err := <-self.exits:
		return err, false
	case <-time.After(StopGrace):
	}
	_ = syscall.Kill(self.group, syscall.SIGKILL)
	return <-self.exits, true
}

func (self Result) Report() (string, error) {
	if self.Interruption != nil {
		note := self.Interruption.Error()
		if self.HasEscalated {
			note += fmt.Sprintf(EscalationNote, StopGrace)
		}
		if errors.Is(self.Interruption, tool.ErrCommandFailed) {
			return stop.Report(self.Output, errors.New(note)), tool.CommandFailed(note)
		}
		return stop.Report(self.Output, errors.New(note)), self.Interruption
	}
	if exit, isExit := errors.AsType[*exec.ExitError](self.Exit); isExit {
		note, wasSignalled := describeExit(exit)
		if wasSignalled {
			return stop.Report(self.Output, errors.New(note)), tool.CommandFailed(note)
		}
		return Status(self.Output, note), tool.CommandFailed(fmt.Sprintf(ExitedWithStatus, exit.ExitCode()))
	}
	if self.Exit != nil {
		return "", self.Exit
	}
	return self.Output, nil
}

func Status(output string, note string) string {
	if strings.TrimSpace(output) == "" {
		return note
	}
	return note + ":\n" + output
}

func describeExit(exit *exec.ExitError) (string, bool) {
	if waitStatus, isWaitStatus := exit.Sys().(syscall.WaitStatus); isWaitStatus && waitStatus.Signaled() {
		if name := unix.SignalName(waitStatus.Signal()); name != "" {
			return fmt.Sprintf(SignalNote, name), true
		}
		return fmt.Sprintf(SignalNumberNote, waitStatus.Signal()), true
	}
	return fmt.Sprintf(ExitNote, exit.ExitCode()), false
}

func closeAll(err error, files ...io.Closer) error {
	for _, file := range files {
		if file != nil {
			_ = file.Close()
		}
	}
	return err
}

type clock struct {
	mutex     sync.Mutex
	isLimited bool
	limit     time.Duration
	budget    time.Duration
	startTime time.Time
	pauses    int
	timer     *time.Timer
}

func newClock(limit time.Duration, isLimited bool) *clock {
	result := &clock{isLimited: isLimited, limit: limit, budget: limit, startTime: time.Now()}
	if isLimited {
		result.timer = time.NewTimer(limit)
	}
	return result
}

func (self *clock) expired() <-chan time.Time {
	if !self.isLimited {
		return nil
	}
	return self.timer.C
}

func (self *clock) pause() {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	if !self.isLimited {
		return
	}
	if self.pauses == 0 && self.timer.Stop() {
		self.budget -= time.Since(self.startTime)
	}
	self.pauses++
}

func (self *clock) resume() {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	if !self.isLimited || self.pauses == 0 {
		return
	}
	self.pauses--
	if self.pauses == 0 {
		self.startTime = time.Now()
		self.timer.Reset(max(self.budget, 0))
	}
}

func (self *clock) stop() {
	if self.isLimited {
		self.timer.Stop()
	}
}
