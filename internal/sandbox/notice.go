package sandbox

import (
	"fmt"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"crdx.org/oh/internal/util"
)

const signalled = 128

var fileSizeOverruns = []string{
	"File size limit exceeded",
}

var processorOverruns = []string{
	"Cpu time limit exceeded",
}

var openFileOverruns = []string{
	"Too many open files",
}

var processOverruns = []string{
	"fork: retry",
	"fork: Resource temporarily unavailable",
	"Cannot fork",
	"pthread_create failed",
	"failed to create new OS thread",
}

func FormatFailureReason(result Result) string {
	if signal, isObserved := findEndingSignal(result); isObserved {
		if name := unix.SignalName(signal); name != "" {
			return name + " stopped the command"
		}
	}
	return fmt.Sprintf("the command exited with status %d", result.ExitCode)
}

func FormatKillNotice(result Result, policy Policy) string {
	signal, isObserved := findEndingSignal(result)

	name := unix.SignalName(signal)
	if name == "" {
		return ""
	}

	openingNote := fmt.Sprintf("note: the shell reports that %s stopped a process.", name)
	if isObserved {
		openingNote = fmt.Sprintf("note: %s stopped the command.", name)
	}

	lines := []string{openingNote}

	if signal == syscall.SIGKILL || signal == syscall.SIGXCPU {
		lines = append(lines, describeProcessorLimit(result, policy)...)
	}
	if signal == syscall.SIGXFSZ {
		lines = append(lines, describeFileSizeLimit(policy)...)
	}

	return strings.Join(lines, "\n")
}

func FormatOverrunNotice(result Result, policy Policy) string {
	var lines []string

	switch {
	case matchesAny(result.Output, fileSizeOverruns):
		lines = describeFileSizeLimit(policy)
	case matchesAny(result.Output, processorOverruns):
		lines = describeProcessorLimit(result, policy)
	case matchesAny(result.Output, openFileOverruns):
		lines = describeOpenFileLimit(policy)
	case matchesAny(result.Output, processOverruns):
		lines = describeProcessLimit(policy)
	default:
		return ""
	}

	openingNote := "note: the sandbox stopped this command for using too much."

	return strings.Join(append([]string{openingNote}, lines...), "\n")
}

func findEndingSignal(result Result) (syscall.Signal, bool) {
	if result.Signal != 0 {
		return result.Signal, true
	}

	if result.ExitCode > signalled {
		return syscall.Signal(result.ExitCode - signalled), false
	}

	return 0, false
}

func describeProcessorLimit(result Result, policy Policy) []string {
	if policy.MaxCPUTime <= 0 {
		return nil
	}

	return []string{
		fmt.Sprintf(
			"the sandbox gives each process %s of processor time, counted across every thread it runs,"+
				" and stops the whole command after %s of wall clock.",
			util.FormatCompactDuration(policy.MaxCPUTime), util.FormatCompactDuration(policy.Timeout),
		),
		fmt.Sprintf(
			"every process this command started used %s of processor time between them.",
			util.FormatCompactDuration(result.CPUTime),
		),
	}
}

func describeFileSizeLimit(policy Policy) []string {
	if policy.MaxFileSize <= 0 {
		return nil
	}

	return []string{fmt.Sprintf(
		"the sandbox lets a command write no more than %s to a single file.",
		util.FormatBytes(policy.MaxFileSize, 3),
	)}
}

func describeOpenFileLimit(policy Policy) []string {
	if policy.MaxOpenFiles <= 0 {
		return nil
	}

	return []string{fmt.Sprintf(
		"the sandbox lets each process hold no more than %d files open at once.",
		policy.MaxOpenFiles,
	)}
}

func describeProcessLimit(policy Policy) []string {
	if policy.MaxProcesses <= 0 {
		return nil
	}

	return []string{fmt.Sprintf(
		"the sandbox lets no more than %d tasks run at once across everything the command started,"+
			" counting each thread as one of them.",
		policy.MaxProcesses,
	)}
}

func matchesAny(output string, wordings []string) bool {
	for _, wording := range wordings {
		if strings.Contains(output, wording) {
			return true
		}
	}

	return false
}
