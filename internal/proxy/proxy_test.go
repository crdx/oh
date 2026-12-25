package proxy

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"testing"
	"time"
)

func serve(t *testing.T) *Proxy {
	t.Helper()

	var listenConfig net.ListenConfig
	listener, err := listenConfig.Listen(t.Context(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	return Serve(t.Context(), listener)
}

func connect(t *testing.T, address string, destination string) (net.Conn, int) {
	t.Helper()

	proxyURL, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	var dialer net.Dialer
	connection, err := dialer.DialContext(t.Context(), "tcp", proxyURL.Host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connection.Close() })

	request := &http.Request{
		Method: http.MethodConnect,
		URL:    &url.URL{Opaque: destination},
		Host:   destination,
		Header: http.Header{},
	}
	if proxyURL.User != nil {
		request.SetBasicAuth(proxyURL.User.Username(), "")
		request.Header["Proxy-Authorization"] = request.Header["Authorization"]
		delete(request.Header, "Authorization")
	}
	if err := request.Write(connection); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(connection)
	response, err := http.ReadResponse(reader, request)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		_ = response.Body.Close()
	}
	return &bufferedConnection{Conn: connection, reader: reader}, response.StatusCode
}

type bufferedConnection struct {
	net.Conn

	reader *bufio.Reader
}

func (self *bufferedConnection) Read(data []byte) (int, error) { return self.reader.Read(data) }

func echoServer(t *testing.T) (string, <-chan struct{}) {
	t.Helper()

	var listenConfig net.ListenConfig
	listener, err := listenConfig.Listen(t.Context(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	accepted := make(chan struct{}, 1)
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			accepted <- struct{}{}
			go func() {
				defer func() { _ = connection.Close() }()
				_, _ = io.Copy(connection, connection)
			}()
		}
	}()
	return listener.Addr().String(), accepted
}

func TestAnAdmittedCommandAccessesAnApprovedDestination(t *testing.T) {
	egress := serve(t)
	destination, _ := echoServer(t)
	var asked []string
	address, revoke := egress.Admit(func(_ context.Context, host string, port string) error {
		asked = append(asked, net.JoinHostPort(host, port))
		return nil
	})
	defer revoke()

	tunnel, status := connect(t, address, destination)
	if status != http.StatusOK {
		t.Fatalf("got %d, want the tunnel open", status)
	}
	if _, err := io.WriteString(tunnel, "hello"); err != nil {
		t.Fatal(err)
	}
	echoed := make([]byte, len("hello"))
	if _, err := io.ReadFull(tunnel, echoed); err != nil || string(echoed) != "hello" {
		t.Errorf("got %q (%v), want the far side's echo", echoed, err)
	}
	if !slices.Equal(asked, []string{destination}) {
		t.Errorf("asked about %q, want only %q", asked, destination)
	}
}

func TestARefusedDestinationIsNeverDialled(t *testing.T) {
	egress := serve(t)
	destination, accepted := echoServer(t)
	address, revoke := egress.Admit(func(context.Context, string, string) error {
		return errors.New("user denied it")
	})
	defer revoke()

	if _, status := connect(t, address, destination); status != http.StatusForbidden {
		t.Errorf("got %d, want the destination refused", status)
	}
	select {
	case <-accepted:
		t.Error("a refused destination was dialled")
	default:
	}
}

func TestOnlyAnAdmittedCommandMayUseTheProxy(t *testing.T) {
	egress := serve(t)
	destination, _ := echoServer(t)
	allow := func(context.Context, string, string) error { return nil }
	address, revoke := egress.Admit(allow)
	revoke()

	parsed, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	for name, attempt := range map[string]string{
		"without a pass":      "http://" + parsed.Host,
		"with a stale pass":   address,
		"with a made-up pass": "http://forged@" + parsed.Host,
	} {
		if _, status := connect(t, attempt, destination); status != http.StatusProxyAuthRequired {
			t.Errorf("%s got %d, want the proxy to ask who it is", name, status)
		}
	}
}

func TestAPlainRequestIsForwardedWithoutItsPass(t *testing.T) {
	egress := serve(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Proxy-Authorization") != "" {
			writer.WriteHeader(http.StatusBadRequest)
		}
		_, _ = io.WriteString(writer, "accessed")
	}))
	t.Cleanup(upstream.Close)
	address, revoke := egress.Admit(func(context.Context, string, string) error { return nil })
	defer revoke()

	proxyURL, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, upstream.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || string(body) != "accessed" {
		t.Errorf("got %s %q, want the page without the pass", response.Status, body)
	}
}

func TestANameAccessesOnlyTheInternetAndTheHostOnlyByItsOwnName(t *testing.T) {
	public := netip.MustParseAddr("93.184.215.14")
	private := netip.MustParseAddr("192.168.1.5")
	loopback := netip.MustParseAddr("127.0.0.1")
	everything := []netip.Addr{public, private, loopback, netip.MustParseAddr("::1")}

	for host, want := range map[string][]netip.Addr{
		"example.com":   {public},
		"localhost":     {public},
		HostName:        {private, loopback, netip.MustParseAddr("::1")},
		"127.0.0.1":     {private, loopback, netip.MustParseAddr("::1")},
		"93.184.215.14": {public},
	} {
		if got := filterAccessible(host, everything); !slices.Equal(got, want) {
			t.Errorf("%s accesses %v, want %v", host, got, want)
		}
	}
}

func TestConnectionsBeyondTheLimitWaitForAFreeOne(t *testing.T) {
	address := serve(t).listener.Addr().String()

	var dialer net.Dialer
	held := make([]net.Conn, 0, connectionLimit)
	for range connectionLimit {
		connection, err := dialer.DialContext(t.Context(), "tcp", address)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = connection.Close() })
		held = append(held, connection)
	}

	waiting, err := dialer.DialContext(t.Context(), "tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = waiting.Close() })
	if _, err := io.WriteString(waiting, "GET http://example.com/ HTTP/1.1\r\nHost: example.com\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(waiting)

	_ = waiting.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	if _, err := reader.ReadByte(); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("got %v, want a connection beyond the limit left waiting", err)
	}

	_ = held[0].Close()
	_ = waiting.SetReadDeadline(time.Now().Add(5 * time.Second))
	response, err := http.ReadResponse(reader, nil)
	if err != nil {
		t.Fatalf("got %v, want an answer once a connection was free", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusProxyAuthRequired {
		t.Errorf("got %d, want %d", response.StatusCode, http.StatusProxyAuthRequired)
	}
}

func TestANameNotWrittenInASCIIIsRefusedWithoutAsking(t *testing.T) {
	egress := serve(t)
	address, revoke := egress.Admit(func(context.Context, string, string) error {
		t.Error("a name not written in ASCII was asked about")
		return nil
	})
	defer revoke()

	if _, status := connect(t, address, "g\u0456thub.com:443"); status != http.StatusForbidden {
		t.Errorf("got %d, want the destination refused", status)
	}
}

func TestALinkLocalAddressIsRefusedWithoutAsking(t *testing.T) {
	egress := serve(t)
	address, revoke := egress.Admit(func(context.Context, string, string) error {
		t.Error("a link-local address was asked about")
		return nil
	})
	defer revoke()

	for _, destination := range []string{"169.254.169.254:80", "[fe80::1]:80", "[::ffff:169.254.169.254]:80"} {
		if _, status := connect(t, address, destination); status != http.StatusForbidden {
			t.Errorf("%s: got %d, want the destination refused", destination, status)
		}
	}
}

func TestOnlyPublicAddressesAreAccessible(t *testing.T) {
	for address, want := range map[string]bool{
		"93.184.216.34":     true,
		"2606:2800:220:1::": true,
		"2001:1::1":         true,
		"2001:3::1":         true,
		"2001:4:112::1":     true,
		"2001:20::1":        true,
		"2001:30::1":        true,
		"127.0.0.1":         false,
		"::1":               false,
		"::ffff:127.0.0.1":  false,
		"0.0.0.0":           false,
		"10.0.0.1":          false,
		"172.16.0.1":        false,
		"192.168.1.1":       false,
		"169.254.169.254":   false,
		"100.64.0.1":        false,
		"192.88.99.2":       false,
		"198.18.0.1":        false,
		"240.0.0.1":         false,
		"255.255.255.255":   false,
		"224.0.0.1":         false,
		"fd00::1":           false,
		"fe80::1":           false,
		"ff02::1":           false,
		"64:ff9b::7f00:1":   false,
		"64:ff9b:1::7f00:1": false,
		"100::1":            false,
		"100:0:0:1::1":      false,
		"2001:2::1":         false,
		"2001:5::1":         false,
		"2001:db8::1":       false,
		"2002::1":           false,
		"3fff::1":           false,
		"5f00::1":           false,
	} {
		isAccessible := NetworkOf(netip.MustParseAddr(address)) == ""
		if isAccessible != want {
			t.Errorf("%s accessible = %t, want %t", address, isAccessible, want)
		}
	}
}
