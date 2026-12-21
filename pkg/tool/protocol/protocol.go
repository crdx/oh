package protocol

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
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

type Call struct {
	Line        []string
	Arguments   tool.Arguments
	Directory   string
	Environment []string
	TimeLimit   time.Duration
}

type Process struct {
	stdin     io.WriteCloser
	stdout    *os.File
	command   *exec.Cmd
	group     int
	exits     chan error
	output    *tool.OutputBuffer
	logReader *os.File
	logEnd    chan struct{}
	timeLimit time.Duration
	timer     *time.Timer
}

type Result struct {
	Exit         error
	Interruption error
	HasEscalated bool
	Output       string
}

func launch(ctx context.Context, call Call) (*Process, error) {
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
	if process.stdin, err = command.StdinPipe(); err != nil {
		return nil, closeAll(err, logReader, logWriter)
	}
	var stdoutWriter *os.File
	if process.stdout, stdoutWriter, err = os.Pipe(); err != nil {
		return nil, closeAll(err, logReader, logWriter)
	}
	command.Stdout = stdoutWriter

	err = priority.Start(command)
	_ = logWriter.Close()
	_ = stdoutWriter.Close()
	if err != nil {
		return nil, closeAll(err, logReader, process.stdout)
	}

	process.group = -command.Process.Pid
	process.output = tool.LiveOutput(ctx)
	if process.output == nil {
		process.output = &tool.OutputBuffer{}
	}
	if !tasks.Managed(ctx) {
		process.timeLimit = call.TimeLimit
		process.timer = time.NewTimer(call.TimeLimit)
	}
	go func() {
		defer close(process.logEnd)
		_, _ = io.Copy(process.output, logReader)
	}()
	go func() { process.exits <- command.Wait() }()
	return process, nil
}

func (self *Process) Wait(ctx context.Context, interrupt <-chan error) Result {
	var expiry <-chan time.Time
	if self.timer != nil {
		defer self.timer.Stop()
		expiry = self.timer.C
	}
	var result Result
	select {
	case result.Exit = <-self.exits:
	case <-ctx.Done():
		result.Interruption = stop.Error(ctx, "the command")
	case <-expiry:
		result.Interruption = tool.CommandFailed(fmt.Sprintf(TimeLimitNote, self.timeLimit.String()))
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
	_ = self.stdin.Close()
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
