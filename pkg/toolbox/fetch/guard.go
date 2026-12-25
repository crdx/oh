package fetch

import (
	"net/http"
	"time"

	"crdx.org/oh/internal/proxy"
)

const (
	handshakeTimeout = 10 * time.Second
	continueTimeout  = time.Second
)

func clientThrough(approve proxy.Approve) *http.Client {
	return &http.Client{
		Timeout: fetchTimeout,
		Transport: &http.Transport{
			DialContext:           approve.Dial,
			ForceAttemptHTTP2:     true,
			DisableKeepAlives:     true,
			TLSHandshakeTimeout:   handshakeTimeout,
			ExpectContinueTimeout: continueTimeout,
		},
	}
}
