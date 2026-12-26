package proxy

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"golang.org/x/net/netutil"
)

const (
	HostName = "host.oh.internal"
	userName = "oh"
)

type Approve func(ctx context.Context, host string, port string) error

type Proxy struct {
	listener net.Listener
	mutex    sync.Mutex
	passes   map[string]pass
}

type pass struct {
	approve    Approve
	revocation chan struct{}
}

const (
	dialTimeout     = 10 * time.Second
	idleTimeout     = 30 * time.Second
	connectionLimit = 128
)

func Serve(ctx context.Context, listener net.Listener) *Proxy {
	self := &Proxy{listener: listener, passes: map[string]pass{}}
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
	revocation := make(chan struct{})
	self.passes[token] = pass{approve: approve, revocation: revocation}
	self.mutex.Unlock()

	revoke := sync.OnceFunc(func() {
		self.mutex.Lock()
		delete(self.passes, token)
		self.mutex.Unlock()
		close(revocation)
	})
	address := url.URL{Scheme: "http", User: url.UserPassword(userName, token), Host: self.listener.Addr().String()}
	return address.String(), revoke
}

func (self *Proxy) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	pass, isAdmitted := self.passOf(request)
	switch {
	case !isAdmitted:
		writer.Header().Set("Proxy-Authenticate", `Basic realm="oh"`)
		http.Error(writer, "only a command run with network=proxy may use this proxy", http.StatusProxyAuthRequired)
	case request.Method == http.MethodConnect:
		pass.approve.tunnel(writer, request, pass.revocation)
	case request.URL.IsAbs():
		pass.approve.forward(writer, request)
	default:
		http.Error(writer, "this is a proxy; send it proxy requests", http.StatusBadRequest)
	}
}

func (self *Proxy) passOf(request *http.Request) (pass, bool) {
	credentials := &http.Request{Header: http.Header{"Authorization": request.Header.Values("Proxy-Authorization")}}
	_, token, hasCredentials := credentials.BasicAuth()
	if !hasCredentials {
		return pass{}, false
	}

	self.mutex.Lock()
	defer self.mutex.Unlock()
	commandPass, isAdmitted := self.passes[token]
	return commandPass, isAdmitted
}

func (self Approve) Dial(ctx context.Context, _ string, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	host = strings.ToLower(host)
	if strings.ContainsFunc(host, func(character rune) bool { return character > unicode.MaxASCII }) {
		return nil, fmt.Errorf("%s is not written in ASCII; write it in its xn-- form", host)
	}

	if literal, err := netip.ParseAddr(host); err == nil && literal.Unmap().IsLinkLocalUnicast() {
		return nil, fmt.Errorf("%s is a link-local address, which the proxy never accesses", host)
	}

	if err := self(ctx, host, port); err != nil {
		return nil, err
	}

	lookup := host
	if host == HostName {
		lookup = "localhost"
	}
	dialer := net.Dialer{
		Timeout: dialTimeout,
		Control: func(_ string, address string, _ syscall.RawConn) error {
			candidate, err := netip.ParseAddrPort(address)
			if err != nil {
				return err
			}
			if !isAccessible(host, candidate.Addr()) {
				return fmt.Errorf("%s is on the host's own network; access the host as %s or by its address", host, HostName)
			}
			return nil
		},
	}
	return dialer.DialContext(ctx, "tcp", net.JoinHostPort(lookup, port))
}

func (self Approve) tunnel(writer http.ResponseWriter, request *http.Request, revocation <-chan struct{}) {
	destination, err := self.Dial(request.Context(), "tcp", request.Host)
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

	join(client, clientBuffer.Reader, destination, revocation)
}

func (self Approve) forward(writer http.ResponseWriter, request *http.Request) {
	forwarder := &httputil.ReverseProxy{
		Rewrite: restoreRequest,
		Transport: &http.Transport{
			DialContext:        self.Dial,
			DisableKeepAlives:  true,
			DisableCompression: true,
		},
		ErrorHandler: func(writer http.ResponseWriter, _ *http.Request, err error) {
			http.Error(writer, err.Error(), http.StatusForbidden)
		},
	}
	forwarder.ServeHTTP(writer, request)
}

func restoreRequest(request *httputil.ProxyRequest) {
	request.Out.URL.RawQuery = request.In.URL.RawQuery
	for _, name := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto"} {
		if values, isPresent := request.In.Header[name]; isPresent {
			request.Out.Header[name] = values
		}
	}
}

func IsLocal(host string) bool {
	literal, err := netip.ParseAddr(host)
	return host == HostName || err == nil && !isPublic(literal)
}

func isAccessible(host string, address netip.Addr) bool {
	return isPublic(address) != IsLocal(host)
}

func isPublic(address netip.Addr) bool {
	return NetworkOf(address) == ""
}

func join(client net.Conn, fromClient io.Reader, destination net.Conn, revocation <-chan struct{}) {
	upload := make(chan struct{})
	go func() {
		defer close(upload)
		_, _ = io.Copy(destination, fromClient)
		if halfCloser, isHalfCloser := destination.(interface{ CloseWrite() error }); isHalfCloser {
			_ = halfCloser.CloseWrite()
		}
	}()

	download := make(chan struct{})
	go func() {
		defer close(download)
		_, _ = io.Copy(client, destination)
	}()

	select {
	case <-download:
	case <-revocation:
	}
	_ = client.Close()
	_ = destination.Close()
	<-download
	<-upload
}
