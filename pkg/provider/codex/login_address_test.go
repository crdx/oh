package codex

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"crdx.org/oh/internal/auth"
)

func TestALoginPresentsWhereToAuthoriseAndTakesTheCallback(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(writer, `{"access_token":%q,"expires_in":3600}`, presentedAccess)
	}))
	t.Cleanup(server.Close)
	TokenURL = server.URL
	t.Cleanup(func() { TokenURL = "" })

	callbackAddress := ListenOnAnyPort(t)
	callbacks := make(chan error, 1)
	err := LoginWithAddress(t.Context(), func(address string) {
		parsed, err := url.Parse(address)
		if err != nil {
			t.Error(err)
			return
		}

		callback := "http://" + callbackAddress() + "/auth/callback" + "?code=granted&state=" + url.QueryEscape(parsed.Query().Get("state"))
		go func() {
			request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, callback, nil)
			if err != nil {
				callbacks <- err
				return
			}
			response, err := http.DefaultClient.Do(request)
			if err == nil {
				_ = response.Body.Close()
			}
			callbacks <- err
		}()
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-callbacks; err != nil {
		t.Fatal(err)
	}

	stored, err := auth.Load(GetCredentialsPath())
	if err != nil {
		t.Fatal(err)
	}
	if stored.Codex == nil || stored.Codex.Access != presentedAccess {
		t.Errorf("stored %+v, want the access the callback earned", stored)
	}
}

func TestALoginDeniedAtTheCallbackSaysSoAndStoresNothing(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())

	callbackAddress := ListenOnAnyPort(t)
	callbacks := make(chan error, 1)
	err := LoginWithAddress(t.Context(), func(address string) {
		parsed, err := url.Parse(address)
		if err != nil {
			t.Error(err)
			return
		}

		callback := "http://" + callbackAddress() + "/auth/callback" + "?error=access_denied&state=" + url.QueryEscape(parsed.Query().Get("state"))
		go func() {
			request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, callback, nil)
			if err != nil {
				callbacks <- err
				return
			}
			response, err := http.DefaultClient.Do(request)
			if err == nil {
				_ = response.Body.Close()
			}
			callbacks <- err
		}()
	})
	if err == nil || !strings.Contains(err.Error(), "authorisation failed: access_denied") {
		t.Fatalf("got %v, want the denial named", err)
	}
	if err := <-callbacks; err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(GetCredentialsPath()); !os.IsNotExist(err) {
		t.Errorf("credentials were stored after a denied login: %v", err)
	}
}

const presentedAccess = "header.eyJodHRwczovL2FwaS5vcGVuYWkuY29tL2F1dGgiOnsiY2hhdGdwdF9hY2NvdW50X2lkIjoiYWNjb3VudCJ9fQ.signature"

func TestALoginAsksForTheScopesCodexAsksFor(t *testing.T) {
	parsed, err := url.Parse(authoriseAddress("verifier", "state"))
	if err != nil {
		t.Fatal(err)
	}

	const wanted = "openid profile email offline_access api.connectors.read api.connectors.invoke"
	if asked := parsed.Query().Get("scope"); asked != wanted {
		t.Errorf("expected the login to ask for %q, and it asked for %q", wanted, asked)
	}
}
