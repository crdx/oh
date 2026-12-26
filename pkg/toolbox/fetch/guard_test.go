package fetch

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/internal/stop"
)

func TestAFetchAsksAboutEveryDestinationItAccesses(t *testing.T) {
	landing := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte(testHTML))
	}))
	defer landing.Close()
	redirect := httptest.NewServer(http.RedirectHandler(landing.URL, http.StatusFound))
	defer redirect.Close()

	var mutex sync.Mutex
	var asked []string
	call, err := New(func() bool { return true }, func(_ context.Context, address string, host string, port string) error {
		mutex.Lock()
		defer mutex.Unlock()
		asked = append(asked, address+" "+net.JoinHostPort(host, port))
		return nil
	}, saveTestHTML).Parse(`{"url":"` + redirect.URL + `","type":"text"}`)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := call.Exec(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := []string{redirect.URL + " " + hostOf(t, redirect.URL), redirect.URL + " " + hostOf(t, landing.URL)}
	if !slices.Equal(asked, want) {
		t.Errorf("asked about %q, want %q", asked, want)
	}
}

func TestARefusedRedirectAccessesNothingMore(t *testing.T) {
	wasAccessed := false
	landing := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		wasAccessed = true
	}))
	defer landing.Close()
	redirect := httptest.NewServer(http.RedirectHandler(landing.URL, http.StatusFound))
	defer redirect.Close()

	refusal := errors.New("the user refused this destination")
	call, err := New(func() bool { return true }, func(_ context.Context, _ string, host string, port string) error {
		if net.JoinHostPort(host, port) == hostOf(t, landing.URL) {
			return refusal
		}
		return nil
	}, saveTestHTML).Parse(`{"url":"` + redirect.URL + `","type":"text"}`)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := call.Exec(t.Context()); !errors.Is(err, refusal) {
		t.Errorf("got %v, want the refusal", err)
	}
	if wasAccessed {
		t.Error("the refused destination was accessed")
	}
}

func TestTheWaitForAnAnswerIsNotCountedAgainstTheFetch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		refusal := errors.New("the user refused this destination")
		call, err := New(func() bool { return true }, func(ctx context.Context, _ string, _ string, _ string) error {
			select {
			case <-time.After(2 * fetchTimeout):
				return refusal
			case <-ctx.Done():
				return ctx.Err()
			}
		}, saveTestHTML).Parse(`{"url":"http://127.0.0.1/","type":"text"}`)
		if err != nil {
			t.Fatal(err)
		}

		if _, err := call.Exec(t.Context()); !errors.Is(err, refusal) {
			t.Errorf("got %v, want the answer that came after the time limit", err)
		}
	})
}

func TestAFetchStoppedAtItsQuestionWithdrawsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancelCause(t.Context())
		wasWithdrawn := false
		call, err := New(func() bool { return true }, func(ctx context.Context, _ string, _ string, _ string) error {
			cancel(stop.Because("user pressed escape"))
			select {
			case <-ctx.Done():
				wasWithdrawn = true
			case <-time.After(time.Minute):
			}
			return ctx.Err()
		}, saveTestHTML).Parse(`{"url":"http://127.0.0.1/","type":"text"}`)
		if err != nil {
			t.Fatal(err)
		}

		_, err = call.Exec(ctx)
		if want := "The tool call did not run (user pressed escape)"; err == nil || err.Error() != want {
			t.Errorf("got %v, want %q", err, want)
		}
		if !wasWithdrawn {
			t.Error("the question outlived its fetch")
		}
	})
}

func TestAFetchByNameNeverAccessesTheHostsOwnNetwork(t *testing.T) {
	service := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte("<html><body>an internal secret</body></html>"))
	}))
	defer service.Close()
	_, port, _ := net.SplitHostPort(hostOf(t, service.URL))

	call, err := New(func() bool { return true }, allowFetch, saveTestHTML).
		Parse(`{"url":"http://localhost:` + port + `","type":"text"}`)
	if err != nil {
		t.Fatal(err)
	}

	output, err := call.Exec(t.Context())
	if err == nil || !strings.Contains(err.Error(), "host.oh.internal") {
		t.Errorf("got %v, want the fetch refused with the host's own name", err)
	}
	if strings.Contains(output.Output, "an internal secret") {
		t.Errorf("the loopback service was read: %q", output.Output)
	}
}

func hostOf(t *testing.T, address string) string {
	t.Helper()

	parsed, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	return parsed.Host
}
