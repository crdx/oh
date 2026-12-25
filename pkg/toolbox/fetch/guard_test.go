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
