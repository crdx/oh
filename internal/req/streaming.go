package req

import (
	"net/http"
	"time"
)

const DefaultStreamTimeout = 10 * time.Minute

type StreamTimeouts struct {
	Response time.Duration
	Idle     time.Duration
}

func newStreamingHTTP(responseTimeout time.Duration) *http.Client {
	transport, isStandard := http.DefaultTransport.(*http.Transport)
	if !isStandard {
		return &http.Client{}
	}
	streaming := transport.Clone()
	streaming.ResponseHeaderTimeout = responseTimeout
	streaming.HTTP2 = &http.HTTP2Config{
		SendPingTimeout: healthCheckAfter,
		PingTimeout:     healthCheckAnswerWithin,
	}
	return &http.Client{Transport: streaming}
}

func (self *Client) TakeStreamTimeouts(timeouts StreamTimeouts) {
	if timeouts.Response > 0 {
		self.http = newStreamingHTTP(timeouts.Response)
	}
	if timeouts.Idle > 0 {
		self.idle = timeouts.Idle
	}
}
