package fetch

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"

	"crdx.org/oh/internal/proxy"
)

func refuseReservedAddress(_ string, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("failed to read address %s: %w", address, err)
	}

	parsedAddress, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("failed to read address %s: %w", host, err)
	}

	if networkName := proxy.NetworkOf(parsedAddress); networkName != "" {
		return fmt.Errorf(
			"%s is %s, and fetch reaches only the public internet",
			parsedAddress, networkName,
		)
	}

	return nil
}

const (
	dialTimeout      = 10 * time.Second
	handshakeTimeout = 10 * time.Second
	keepAlivePeriod  = 30 * time.Second
	idleTimeout      = 90 * time.Second
	continueTimeout  = time.Second
	idleConnections  = 10
)

func publicTransport() *http.Transport {
	dialer := &net.Dialer{
		Timeout:   dialTimeout,
		KeepAlive: keepAlivePeriod,
		Control:   refuseReservedAddress,
	}

	return &http.Transport{
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          idleConnections,
		IdleConnTimeout:       idleTimeout,
		TLSHandshakeTimeout:   handshakeTimeout,
		ExpectContinueTimeout: continueTimeout,
	}
}
