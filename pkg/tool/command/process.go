package command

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
	"crdx.org/oh/pkg/tool/protocol"
)

const (
	stopGrace        = 2 * time.Second
	strayOutputGrace = time.Second
)

type execution struct {
	Name        string
	Line        []string
	Arguments   tool.Arguments
	Directory   string
	Environment []string
	TimeLimit   time.Duration
	IsArgv      bool
	Sketch      *sketch
	Approve     func(ctx context.Context, request protocol.Approval) (map[string]string, error)
}

type child struct {
	stdin     io.WriteCloser
	stdout    *os.File
	command   *exec.Cmd
	group     int
	exits     chan error
	output    *tool.OutputBuffer
	logReader *os.File
	logEnd    chan struct{}
	timeLimit time.Duration
	expiry    <-chan struct{}
	release   func()
}

type conclusion struct {
	Exit         error
	Interruption error
	HasEscalated bool
	Output       string
}

func launch(ctx context.Context, call execution) (*child, error) {
	//nolint:gosec // the person declared this executable themselves, and every argument is its own word
	command := exec.CommandContext(context.WithoutCancel(ctx), call.Line[0], call.Line[1:]...)
	command.Dir = call.Directory
	command.Env = call.Environment
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	logReader, logWriter, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	process := &child{command: command, logReader: logReader, logEnd: make(chan struct{}), exits: make(chan error, 1)}
	command.Stderr = logWriter
	var stdoutWriter *os.File
	if call.IsArgv {
		process.stdin = noInput{}
		command.Stdout = logWriter
	} else {
		if process.stdin, err = command.StdinPipe(); err != nil {
			return nil, closeAll(err, logReader, logWriter)
		}
		if process.stdout, stdoutWriter, err = os.Pipe(); err != nil {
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
		return nil, closeAll(err, logReader, process.stdout)
	}

	process.group = -command.Process.Pid
	process.output = tool.GetLiveOutput(ctx)
	if process.output == nil {
		process.output = &tool.OutputBuffer{}
	}
	clock, release := ctx, func() {}
	if !tasks.IsManaged(ctx) {
		process.timeLimit = call.TimeLimit
		clock, release = tasks.StartActiveTimeout(ctx, call.TimeLimit)
	}
	process.expiry, process.release = clock.Done(), release
	go func() {
		defer close(process.logEnd)
		_, _ = io.Copy(process.output, logReader)
	}()
	go func() { process.exits <- command.Wait() }()
	return process, nil
}

func (self *child) Wait(ctx context.Context, interrupt <-chan error) conclusion {
	defer self.release()
	var result conclusion
	select {
	case result.Exit = <-self.exits:
	case <-self.expiry:
		if ctx.Err() != nil {
			result.Interruption = stop.BuildError(ctx, "the command")
		} else {
			result.Interruption = tool.BuildCommandFailure(fmt.Sprintf(timeLimitNote, self.timeLimit.String()))
		}
	case result.Interruption = <-interrupt:
	}
	if result.Interruption != nil {
		result.Exit, result.HasEscalated = self.halt()
	}
	_ = syscall.Kill(self.group, syscall.SIGKILL)

	select {
	case <-self.logEnd:
	case <-time.After(strayOutputGrace):
		_ = self.logReader.Close()
		<-self.logEnd
	}
	_ = self.logReader.Close()
	result.Output = strings.TrimRight(self.output.Report(), "\n")
	return result
}

func (self *child) halt() (error, bool) {
	_ = self.stdin.Close()
	_ = syscall.Kill(self.group, syscall.SIGTERM)
	select {
	case err := <-self.exits:
		return err, false
	case <-time.After(stopGrace):
	}
	_ = syscall.Kill(self.group, syscall.SIGKILL)
	return <-self.exits, true
}

func (self conclusion) Report() (string, error) {
	if self.Interruption != nil {
		note := self.Interruption.Error()
		if self.HasEscalated {
			note += fmt.Sprintf(escalationNote, stopGrace)
		}
		if errors.Is(self.Interruption, tool.ErrCommandFailed) {
			return stop.Report(self.Output, errors.New(note)), tool.BuildCommandFailure(note)
		}
		return stop.Report(self.Output, errors.New(note)), self.Interruption
	}
	if exit, isExit := errors.AsType[*exec.ExitError](self.Exit); isExit {
		note, wasSignalled := describeExit(exit)
		if wasSignalled {
			return stop.Report(self.Output, errors.New(note)), tool.BuildCommandFailure(note)
		}
		return formatStatus(self.Output, note), tool.BuildCommandFailure(fmt.Sprintf(exitedWithStatus, exit.ExitCode()))
	}
	if self.Exit != nil {
		return "", self.Exit
	}
	return self.Output, nil
}

func formatStatus(output string, note string) string {
	if strings.TrimSpace(output) == "" {
		return note
	}
	return note + ":\n" + output
}

func describeExit(exit *exec.ExitError) (string, bool) {
	if waitStatus, isWaitStatus := exit.Sys().(syscall.WaitStatus); isWaitStatus && waitStatus.Signaled() {
		if name := unix.SignalName(waitStatus.Signal()); name != "" {
			return fmt.Sprintf(signalNote, name), true
		}
		return fmt.Sprintf(signalNumberNote, waitStatus.Signal()), true
	}
	return fmt.Sprintf(exitNote, exit.ExitCode()), false
}

func closeAll(err error, files ...io.Closer) error {
	for _, file := range files {
		if file != nil {
			_ = file.Close()
		}
	}
	return err
}
