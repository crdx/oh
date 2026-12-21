package proxy

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/net/netutil"
)

const HostName = "host.oh.internal"

type Approve func(ctx context.Context, host string, port string) error

type Proxy struct {
	listener net.Listener
	mutex    sync.Mutex
	passes   map[string]Approve
}

const (
	idleTimeout     = 30 * time.Second
	connectionLimit = 128
)

func Serve(ctx context.Context, listener net.Listener) *Proxy {
	self := &Proxy{listener: listener, passes: map[string]Approve{}}
	server := &http.Server{
		Handler:           self,
		ReadHeaderTimeout: idleTimeout,
		IdleTimeout:       idleTimeout,
		ErrorLog:          log.New(io.Discard, "", 0),
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	context.AfterFunc(ctx, func() { _ = server.Close() })
	go func() { _ = server.Serve(netutil.LimitListener(listener, connectionLimit)) }()

	return self
}

func (self *Proxy) Admit(approve Approve) (string, func()) {
	token := rand.Text()

	self.mutex.Lock()
	self.passes[token] = approve
	self.mutex.Unlock()

	revoke := func() {
		self.mutex.Lock()
		delete(self.passes, token)
		self.mutex.Unlock()
	}
	return "http://" + token + "@" + self.listener.Addr().String(), revoke
}

func (self *Proxy) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	approve, isAdmitted := self.passOf(request)
	switch {
	case !isAdmitted:
		writer.Header().Set("Proxy-Authenticate", `Basic realm="oh"`)
		http.Error(writer, "only a command run with network=proxy may use this proxy", http.StatusProxyAuthRequired)
	case request.Method == http.MethodConnect:
		approve.tunnel(writer, request)
	case request.URL.IsAbs():
		approve.forward(writer, request)
	default:
		http.Error(writer, "this is a proxy; send it proxy requests", http.StatusBadRequest)
	}
}

func (self *Proxy) passOf(request *http.Request) (Approve, bool) {
	credentials := &http.Request{Header: http.Header{"Authorization": request.Header.Values("Proxy-Authorization")}}
	token, _, hasCredentials := credentials.BasicAuth()
	if !hasCredentials {
		return nil, false
	}

	self.mutex.Lock()
	defer self.mutex.Unlock()
	approve, isAdmitted := self.passes[token]
	return approve, isAdmitted
}

func (self Approve) tunnel(writer http.ResponseWriter, request *http.Request) {
	destination, err := self.dial(request.Context(), request.Host)
	if err != nil {
		http.Error(writer, err.Error(), http.StatusForbidden)
		return
	}
	defer func() { _ = destination.Close() }()

	client, clientBuffer, err := http.NewResponseController(writer).Hijack()
	if err != nil {
		return
	}
	defer func() { _ = client.Close() }()

	if _, err := clientBuffer.WriteString("HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		return
	}
	if err := clientBuffer.Flush(); err != nil {
		return
	}

	join(client, clientBuffer.Reader, destination)
}

func (self Approve) forward(writer http.ResponseWriter, request *http.Request) {
	forwarder := &httputil.ReverseProxy{
		Rewrite: func(*httputil.ProxyRequest) {},
		Transport: &http.Transport{
			DialContext:       func(ctx context.Context, _ string, address string) (net.Conn, error) { return self.dial(ctx, address) },
			DisableKeepAlives: true,
		},
		ErrorHandler: func(writer http.ResponseWriter, _ *http.Request, err error) {
			http.Error(writer, err.Error(), http.StatusForbidden)
		},
	}
	forwarder.ServeHTTP(writer, request)
}

func (self Approve) dial(ctx context.Context, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	host = strings.ToLower(host)
	if strings.ContainsFunc(host, func(character rune) bool { return character > unicode.MaxASCII }) {
		return nil, fmt.Errorf("%s is not written in ASCII; write it in its xn-- form", host)
	}

	if literal, err := netip.ParseAddr(host); err == nil && literal.Unmap().IsLinkLocalUnicast() {
		return nil, fmt.Errorf("%s is a link-local address, which the proxy never reaches", host)
	}

	if err := self(ctx, host, port); err != nil {
		return nil, err
	}

	lookup := host
	if host == HostName {
		lookup = "localhost"
	}
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", lookup)
	if err != nil {
		return nil, err
	}

	candidates := reachable(host, addresses)
	if len(candidates) == 0 {
		return nil, fmt.Errorf("%s is on the host's own network; reach the host as %s or by its address", host, HostName)
	}

	var dialer net.Dialer
	var failures []error
	for _, candidate := range candidates {
		connection, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(candidate.String(), port))
		if err == nil {
			return connection, nil
		}
		failures = append(failures, err)
	}
	return nil, errors.Join(failures...)
}

func reachable(host string, addresses []netip.Addr) []netip.Addr {
	isLocal := host == HostName
	if literal, err := netip.ParseAddr(host); err == nil {
		isLocal = !isPublic(literal)
	}

	var candidates []netip.Addr
	for _, address := range addresses {
		if isPublic(address) != isLocal {
			candidates = append(candidates, address.Unmap())
		}
	}
	return candidates
}

func isPublic(address netip.Addr) bool {
	return NetworkOf(address) == ""
}

func join(client net.Conn, fromClient io.Reader, destination net.Conn) {
	upload := make(chan struct{})
	go func() {
		defer close(upload)
		_, _ = io.Copy(destination, fromClient)
		closeWrite(destination)
	}()

	_, _ = io.Copy(client, destination)
	closeWrite(client)
	<-upload
}

func closeWrite(connection net.Conn) {
	if halfCloser, isHalfCloser := connection.(interface{ CloseWrite() error }); isHalfCloser {
		_ = halfCloser.CloseWrite()
	}
}
