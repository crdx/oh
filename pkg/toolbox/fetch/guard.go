package fetch

import (
	"context"
	"net"
	"net/http"
	"time"

	"crdx.org/oh/internal/proxy"
)

const (
	handshakeTimeout = 10 * time.Second
	continueTimeout  = time.Second
)

func buildClient(ctx context.Context, approve proxy.Approve) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext: func(_ context.Context, network string, address string) (net.Conn, error) {
				return approve.Dial(ctx, network, address)
			},
			ForceAttemptHTTP2:     true,
			DisableKeepAlives:     true,
			TLSHandshakeTimeout:   handshakeTimeout,
			ExpectContinueTimeout: continueTimeout,
		},
	}
}
