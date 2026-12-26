package codex

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"crdx.org/oh/internal/oauth"
	"crdx.org/oh/internal/req"
	"crdx.org/oh/internal/util"
)

const (
	authoriseURL = "https://auth.openai.com/oauth/authorize"
	tokenURL     = "https://auth.openai.com/oauth/token" //nolint:gosec // an address, not a credential
	clientID     = "app_EMoamEEZ73f0CkXaXp7hrann"
	callbackHost = "127.0.0.1:1455"
	callbackPath = "/auth/callback"
	redirectURL  = "http://localhost:1455" + callbackPath
	Scope        = "openid profile email offline_access api.connectors.read api.connectors.invoke"
)

func LoginWithAddress(ctx context.Context, presentAddress func(string)) error {
	return LoginWithRedirect(ctx, presentAddress, nil)
}

func LoginWithRedirect(
	ctx context.Context,
	presentAddress func(string),
	redirects <-chan string,
) error {
	verifier := util.NewToken()
	state := util.NewToken()

	listener, err := callbackListener(ctx)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", callbackHost, err)
	}

	address := authoriseAddress(verifier, state)
	presentAddress(address)

	code, err := oauth.WaitForCode(ctx, listener, callbackPath, state, redirects)
	if err != nil {
		return err
	}

	credentials, err := exchange(ctx, code, verifier)
	if err != nil {
		return err
	}

	return saveCredentials(GetCredentialsPath(), credentials)
}

var callbackListener = listenOnCallbackHost

func listenOnCallbackHost(ctx context.Context) (net.Listener, error) {
	var config net.ListenConfig

	return config.Listen(ctx, "tcp", buildCallbackAddress())
}

var CallbackHost string

func buildCallbackAddress() string {
	if CallbackHost != "" {
		return CallbackHost
	}

	return callbackHost
}

func authoriseAddress(verifier string, state string) string {
	digest := sha256.Sum256([]byte(verifier))

	query := url.Values{
		"response_type":              {"code"},
		"client_id":                  {clientID},
		"redirect_uri":               {redirectURL},
		"scope":                      {Scope},
		"state":                      {state},
		"code_challenge":             {base64.RawURLEncoding.EncodeToString(digest[:])},
		"code_challenge_method":      {"S256"},
		"id_token_add_organizations": {"true"},
		"codex_cli_simplified_flow":  {"true"},
		"originator":                 {Originator},
	}

	return authoriseURL + "?" + query.Encode()
}

func exchange(ctx context.Context, code string, verifier string) (*Credentials, error) {
	credentials, err := postForm(ctx, loginRequests, url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {code},
		"redirect_uri":  {redirectURL},
		"code_verifier": {verifier},
	})
	if err != nil {
		return nil, fmt.Errorf("exchange the code: %w", err)
	}

	credentials.AccountID, err = parseAccountID(credentials.Access)
	if err != nil {
		return nil, fmt.Errorf("exchange the code: %w", err)
	}

	credentials.Scope = Scope

	return credentials, nil
}

func refreshToken(requests *req.Client, refresh string) (*Credentials, error) {
	credentials, err := postForm(context.Background(), requests, url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {clientID},
		"refresh_token": {refresh},
	})
	if err != nil {
		return nil, err
	}

	credentials.AccountID, _ = parseAccountID(credentials.Access)

	return credentials, nil
}

const authTimeout = 30 * time.Second

var loginRequests = req.New(authTimeout)

func postForm(ctx context.Context, requests *req.Client, form url.Values) (*Credentials, error) {
	var payload struct {
		Access    string `json:"access_token"`
		Refresh   string `json:"refresh_token"`
		ExpiresIn int64  `json:"expires_in"`
	}

	if err := requests.PostForm(ctx, resolveTokenEndpoint(), form, &payload); err != nil {
		return nil, err
	}

	if payload.Access == "" {
		return nil, errors.New("the token response carried no access token")
	}

	return &Credentials{
		Access:    payload.Access,
		Refresh:   payload.Refresh,
		ExpiresAt: time.Now().Add(time.Duration(payload.ExpiresIn) * time.Second).UnixMilli(),
	}, nil
}

var TokenURL string

func resolveTokenEndpoint() string {
	if TokenURL != "" {
		return TokenURL
	}

	return tokenURL
}

func parseAccountID(access string) (string, error) {
	parts := strings.Split(access, ".")
	if len(parts) < 2 {
		return "", errors.New("the access token is not a JWT")
	}

	body, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", fmt.Errorf("decode the access token: %w", err)
	}

	var claims struct {
		Auth struct {
			AccountID string `json:"chatgpt_account_id"`
		} `json:"https://api.openai.com/auth"`
	}

	if err := json.Unmarshal(body, &claims); err != nil {
		return "", fmt.Errorf("read the access token claims: %w", err)
	}

	if claims.Auth.AccountID == "" {
		return "", errors.New("the access token names no ChatGPT account")
	}

	return claims.Auth.AccountID, nil
}
