package oauth

import (
	"fmt"
	"net"
	"net/http"
	"testing"
)

func TestWaitForCodeAcceptsTheLoopbackCallback(t *testing.T) {
	var listenConfig net.ListenConfig

	listener, err := listenConfig.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	result := make(chan struct {
		code string
		err  error
	}, 1)
	go func() {
		code, err := WaitForCode(t.Context(), listener, "/callback", "expected", nil)
		result <- struct {
			code string
			err  error
		}{code: code, err: err}
	}()

	address := fmt.Sprintf("http://%s/callback?code=accepted&state=expected", listener.Addr())

	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, address, nil)
	if err != nil {
		t.Fatal(err)
	}

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()

	got := <-result
	if got.err != nil {
		t.Fatal(got.err)
	}
	if got.code != "accepted" {
		t.Errorf("got code %q", got.code)
	}
}

func TestWaitForCodeValidatesTheStateOfAnError(t *testing.T) {
	for _, test := range []struct {
		query string
		want  string
	}{
		{query: "error=denied", want: "the callback state did not match"},
		{query: "error=denied&state=wrong", want: "the callback state did not match"},
		{query: "error=denied&state=expected", want: "authorisation failed: denied"},
	} {
		var listenConfig net.ListenConfig

		listener, err := listenConfig.Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}

		result := make(chan error, 1)
		go func() {
			_, err := WaitForCode(t.Context(), listener, "/callback", "expected", nil)
			result <- err
		}()

		address := fmt.Sprintf("http://%s/callback?%s", listener.Addr(), test.query)
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, address, nil)
		if err != nil {
			t.Fatal(err)
		}

		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()

		if err := <-result; err == nil || err.Error() != test.want {
			t.Errorf("%s: got %v, want %q", test.query, err, test.want)
		}
	}
}

func TestWaitForCodeAcceptsAPastedRedirect(t *testing.T) {
	var listenConfig net.ListenConfig

	listener, err := listenConfig.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	redirects := make(chan string, 1)
	redirects <- "http://localhost:53692/callback?code=accepted&state=expected"

	code, err := WaitForCode(t.Context(), listener, "/callback", "expected", redirects)
	if err != nil {
		t.Fatal(err)
	}
	if code != "accepted" {
		t.Errorf("got code %q", code)
	}
}

func TestWaitForCodeKeepsWaitingThroughARequestForAnotherPath(t *testing.T) {
	var listenConfig net.ListenConfig

	listener, err := listenConfig.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	result := make(chan struct {
		code string
		err  error
	}, 1)
	go func() {
		code, err := WaitForCode(t.Context(), listener, "/callback", "expected", nil)
		result <- struct {
			code string
			err  error
		}{code: code, err: err}
	}()

	for _, visit := range []struct {
		path string
		want int
	}{
		{"/favicon.ico", http.StatusNotFound},
		{"/callback?code=accepted&state=expected", http.StatusOK},
	} {
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, fmt.Sprintf("http://%s%s", listener.Addr(), visit.path), nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		if response.StatusCode != visit.want {
			t.Errorf("%s answered %d, want %d", visit.path, response.StatusCode, visit.want)
		}
	}

	got := <-result
	if got.err != nil || got.code != "accepted" {
		t.Errorf("got code %q and %v, want the code after the stray request", got.code, got.err)
	}
}
