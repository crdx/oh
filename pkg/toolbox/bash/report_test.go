package bash

import (
	"errors"
	"strings"
	"syscall"
	"testing"
	"time"

	"crdx.org/oh/internal/sandbox"

	"crdx.org/oh/pkg/tool"
)

func TestAnUnfinishedCommandKeepsItsOutputAndSaysWhyItEnded(t *testing.T) {
	stopped := errors.New("The command stopped because the user pressed escape. It ran for 12s")

	tests := map[string]struct {
		output string
		err    error
		want   string
	}{
		"output and a stop": {
			output: "compiling\n",
			err:    stopped,
			want:   "compiling\nnote: The command stopped because the user pressed escape. It ran for 12s.",
		},
		"trailing blank lines": {
			output: "compiling\n\n\n",
			err:    stopped,
			want:   "compiling\nnote: The command stopped because the user pressed escape. It ran for 12s.",
		},
		"a timeout": {
			output: "compiling\n",
			err:    errors.New("The command stopped because it reached its 2m time limit"),
			want:   "compiling\nnote: The command stopped because it reached its 2m time limit.",
		},
		"nothing written": {
			output: "",
			err:    stopped,
			want:   "",
		},
		"nothing but whitespace": {
			output: " \n\t\n",
			err:    stopped,
			want:   "",
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			if got := unfinished(test.output, test.err); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}

func TestWhatACommandProducedIsMeasured(t *testing.T) {
	metrics := tool.ToolCallMetrics{Kind: tool.MetricResources}

	if got := measured("one\ntwo\n", &metrics); got != "one\ntwo\n" {
		t.Errorf("got %q, want the text back unchanged", got)
	}
	if metrics.Lines != 2 || metrics.Bytes != 8 || metrics.TotalBytes != 8 {
		t.Errorf("got %+v, want 2 lines and 8 bytes", metrics)
	}
	if metrics.Kind != tool.MetricResources {
		t.Errorf("got kind %q, want what a command reports", metrics.Kind)
	}
}

func TestNothingProducedIsMeasuredAsNothing(t *testing.T) {
	metrics := tool.ToolCallMetrics{Kind: tool.MetricResources}

	measured("", &metrics)

	if metrics.Lines != 0 || metrics.Bytes != 0 {
		t.Errorf("got %+v, want an empty report to measure as empty", metrics)
	}
}

func killTestPolicy() sandbox.Policy {
	return sandbox.Policy{
		Timeout:     5 * time.Minute,
		MaxCPUTime:  time.Hour,
		MaxFileSize: 1024 << 20,
		Write:       []string{"/workspace"},
	}
}

func TestACommandKilledForItsProcessorTimeIsToldTheLimitAndWhatItUsed(t *testing.T) {
	result := sandbox.Result{
		ExitCode: 137,
		CPUTime:  90 * time.Minute,
		Output:   "error: recipe `lint1` was terminated on line 104 by signal 9",
	}

	got := report(result, killTestPolicy())

	for _, want := range []string{
		"SIGKILL stopped a process",
		"each process 1h of processor time",
		"counted across every thread it runs",
		"after 5m of wall clock",
		"used 1h 30m of processor time between them",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("got %q, want it to mention %q", got, want)
		}
	}
}

func TestAnUnkilledFailureIsAccusedOfNothing(t *testing.T) {
	for name, code := range map[string]int{
		"an ordinary failure":       1,
		"a status of the boundary":  128,
		"a status above any signal": 255,
	} {
		got := report(sandbox.Result{ExitCode: code, Output: "make: *** [all] Error 1"}, killTestPolicy())
		if strings.Contains(got, "killed by") {
			t.Errorf("%s: got %q, want no kill claimed", name, got)
		}
	}
}

func TestAnObservedSignalIsPreferredToTheExitStatus(t *testing.T) {
	result := sandbox.Result{ExitCode: 139, Signal: syscall.SIGXFSZ}

	got := report(result, killTestPolicy())

	if !strings.Contains(got, "SIGXFSZ stopped the command") || strings.Contains(got, "SIGSEGV") {
		t.Errorf("got %q, want what was seen rather than what the status implies", got)
	}
}
