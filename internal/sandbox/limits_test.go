package sandbox

import (
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestALimitThatIsNotALimitIsRefused(t *testing.T) {
	for _, test := range []struct {
		name   string
		policy Policy
		want   string
	}{
		{name: "a negative file size", policy: Policy{MaxFileSize: -1}, want: "is not a size"},
		{name: "a negative file count", policy: Policy{MaxOpenFiles: -1}, want: "is not a count"},
		{name: "a negative process count", policy: Policy{MaxProcesses: -1}, want: "is not a count"},
		{name: "a sub-second cpu limit", policy: Policy{MaxCPUTime: time.Millisecond}, want: "no time at all"},
	} {
		err := test.policy.checkSane()
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: got %v, want a complaint mentioning %q", test.name, err, test.want)
		}
	}
}

func TestALimitThatCanBeMetIsAccepted(t *testing.T) {
	policy := Policy{MaxFileSize: 1024, MaxOpenFiles: 64, MaxProcesses: 64, MaxCPUTime: time.Second}

	if err := policy.checkSane(); err != nil {
		t.Errorf("got %v, want a policy that can be met", err)
	}
}

func TestAScratchCoveringAGrantIsRefusedAndTheScratchItselfIsNot(t *testing.T) {
	covered := Policy{TmpDir: "/scratch", Read: []string{TmpDir + "/elsewhere"}}
	if err := covered.checkReachable(); err == nil || !strings.Contains(err.Error(), "granted but unreachable") {
		t.Errorf("got %v, want the covered grant to be named", err)
	}

	itself := Policy{TmpDir: "/scratch", Write: []string{TmpDir}}
	if err := itself.checkReachable(); err != nil {
		t.Errorf("got %v, want the scratch itself to be granted", err)
	}

	elsewhere := Policy{Read: []string{TmpDir + "/elsewhere"}}
	if err := elsewhere.checkReachable(); err != nil {
		t.Errorf("got %v, want a policy without a scratch to grant what it likes", err)
	}
}

const coverableFileSize = 64 << 20

func TestTheLimitsAPolicyNamesAreTheOnesTheCommandGets(t *testing.T) {
	if !insideChildProcess() {
		runAgainInChildProcess(t)
		return
	}

	policy := Policy{
		MaxCPUTime:   30 * time.Second,
		MaxFileSize:  coverableFileSize,
		MaxOpenFiles: 64,
		MaxProcesses: 128,
	}
	if err := applyLimits(policy); err != nil {
		t.Fatalf("could not apply the limits: %v", err)
	}

	for _, test := range []struct {
		name     string
		resource int
		want     uint64
	}{
		{name: "core", resource: unix.RLIMIT_CORE, want: 0},
		{name: "processor time", resource: unix.RLIMIT_CPU, want: 30},
		{name: "file size", resource: unix.RLIMIT_FSIZE, want: coverableFileSize},
		{name: "open files", resource: unix.RLIMIT_NOFILE, want: 64},
		{name: "processes", resource: unix.RLIMIT_NPROC, want: 128},
	} {
		var limit unix.Rlimit
		if err := unix.Getrlimit(test.resource, &limit); err != nil {
			t.Fatalf("%s: could not read the limit: %v", test.name, err)
		}
		if limit.Cur != test.want || limit.Max != test.want {
			t.Errorf("%s: got %d and %d, want both to be %d", test.name, limit.Cur, limit.Max, test.want)
		}
	}
}

func TestAPolicyNamingNoLimitsLeavesThemAloneApartFromCores(t *testing.T) {
	if !insideChildProcess() {
		runAgainInChildProcess(t)
		return
	}

	untouched := []struct {
		name     string
		resource int
	}{
		{name: "descriptor", resource: unix.RLIMIT_NOFILE},
		{name: "process", resource: unix.RLIMIT_NPROC},
	}

	before := make([]unix.Rlimit, len(untouched))
	for i, limit := range untouched {
		if err := unix.Getrlimit(limit.resource, &before[i]); err != nil {
			t.Fatalf("%s: could not read the limit: %v", limit.name, err)
		}
	}

	if err := applyLimits(Policy{}); err != nil {
		t.Fatalf("could not apply the limits: %v", err)
	}

	for i, limit := range untouched {
		var after unix.Rlimit
		if err := unix.Getrlimit(limit.resource, &after); err != nil {
			t.Fatalf("%s: could not read the limit: %v", limit.name, err)
		}
		if after != before[i] {
			t.Errorf("got %+v, want the %s limit left at %+v", after, limit.name, before[i])
		}
	}

	var cores unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_CORE, &cores); err != nil {
		t.Fatalf("could not read the limit: %v", err)
	}
	if cores.Cur != 0 || cores.Max != 0 {
		t.Errorf("got core limit %+v, want no core dump of a confined command", cores)
	}
}

func TestALimitAboveTheInheritedCeilingIsClampedToIt(t *testing.T) {
	var ceiling unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NPROC, &ceiling); err != nil {
		t.Skipf("the task ceiling could not be read: %v", err)
	}
	if ceiling.Max == unix.RLIM_INFINITY {
		t.Skip("there is no ceiling to clamp to")
	}

	//nolint:gosec // the ceiling is a count that fits
	if err := applyLimits(Policy{MaxProcesses: int64(ceiling.Max) * 2}); err != nil {
		t.Errorf("asking for more tasks than the ceiling allows failed instead of clamping: %v", err)
	}

	var applied unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NPROC, &applied); err != nil {
		t.Fatal(err)
	}
	if applied.Cur != ceiling.Max {
		t.Errorf("got a limit of %d tasks, want it clamped to the ceiling of %d", applied.Cur, ceiling.Max)
	}
}
