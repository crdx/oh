package req_test

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"crdx.org/oh/internal/req"
)

func TestTheResponseTimeoutIsTaken(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		_, _ = io.Copy(io.Discard, request.Body)
		<-request.Context().Done()
	}))
	t.Cleanup(server.Close)
	client := req.NewStreaming(time.Minute, time.Minute)
	client.TakeStreamTimeouts(req.StreamTimeouts{Response: 30 * time.Millisecond, Idle: time.Second})
	started := time.Now()
	body, _, err := client.Stream(t.Context(), server.URL, nil, nil)
	if body != nil {
		_ = body.Close()
	}
	var timeout net.Error
	if !errors.As(err, &timeout) || !timeout.Timeout() {
		t.Fatalf("the request did not time out: %v", err)
	}
	if took := time.Since(started); took >= time.Second {
		t.Errorf("the request kept the original timeout: %s", took)
	}
}

func TestTheStreamIdleTimeoutIsTaken(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = io.Copy(io.Discard, request.Body)
		writer.WriteHeader(http.StatusOK)
		if err := http.NewResponseController(writer).Flush(); err != nil {
			t.Error(err)
			return
		}
		<-request.Context().Done()
	}))
	t.Cleanup(server.Close)
	client := req.NewStreaming(time.Minute, time.Minute)
	client.CheckIdleEvery(5 * time.Millisecond)
	client.TakeStreamTimeouts(req.StreamTimeouts{Response: time.Second, Idle: 30 * time.Millisecond})
	body, _, err := client.Stream(t.Context(), server.URL, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.ReadAll(body)
	_ = body.Close()
	var idle *req.IdleError
	if !errors.As(err, &idle) || idle.After != 30*time.Millisecond {
		t.Errorf("the stream did not take the idle timeout: %v", err)
	}
}
