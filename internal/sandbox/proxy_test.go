package sandbox_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"crdx.org/oh/internal/proxy"
	"crdx.org/oh/internal/sandbox"
	"crdx.org/oh/internal/sandbox/keeper"
)

func TestASandboxedCommandLeavesOnlyThroughItsProxyPass(t *testing.T) {
	requireLandlock(t)

	keeperProcess, err := keeper.Open(t.Context())
	if err != nil {
		t.Skipf("the keeper is unavailable: %v", err)
	}
	t.Cleanup(func() { _ = keeperProcess.Close() })
	listener, err := keeperProcess.Listen(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	egress := proxy.Serve(t.Context(), listener)

	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(writer, "accessed the host")
	}))
	t.Cleanup(upstream.Close)
	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}

	address, revoke := egress.Admit(func(context.Context, string, string) error { return nil })
	defer revoke()
	proxyURL, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	pass := base64.StdEncoding.EncodeToString([]byte(proxyURL.User.Username() + ":"))

	request := func(host string, authorization string) string {
		return fmt.Sprintf(
			`exec 3<>/dev/tcp/%s/%s && printf 'GET http://%s/ HTTP/1.1\r\nHost: %s\r\n%sConnection: close\r\n\r\n' >&3 && cat <&3`,
			proxyURL.Hostname(), proxyURL.Port(), host, host, authorization,
		)
	}
	passHeader := `Proxy-Authorization: Basic ` + pass + `\r\n`
	byName := net.JoinHostPort(proxy.HostName, target.Port())
	directory := t.TempDir()
	policy := sandbox.Policy{Write: []string{directory}, Env: []string{"PATH"}}
	runner := sandbox.ViaKeeper(keeperProcess)

	for name, test := range map[string]struct {
		command string
		want    string
	}{
		"with its pass":      {command: request(target.Host, passHeader), want: "accessed the host"},
		"by the host's name": {command: request(byName, passHeader), want: "accessed the host"},
		"without its pass":   {command: request(target.Host, ""), want: "407 Proxy Authentication Required"},
		"around the proxy":   {command: "exec 3<>/dev/tcp/" + target.Hostname() + "/" + target.Port() + " && echo connected", want: "Connection refused"},
	} {
		t.Run(name, func(t *testing.T) {
			result, err := runner.Run(t.Context(), directory, test.command, policy)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(result.Output, test.want) {
				t.Errorf("got %q, want it to say %q", result.Output, test.want)
			}
		})
	}
}
