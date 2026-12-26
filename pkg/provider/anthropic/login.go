package anthropic

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"time"

	"crdx.org/oh/internal/oauth"
	"crdx.org/oh/internal/req"
	"crdx.org/oh/internal/util"
)

const (
	authoriseURL = "https://claude.ai/oauth/authorize"
	tokenURL     = "https://platform.claude.com/v1/oauth/token" //nolint:gosec // an address, not a credential
	clientID     = "9d1c250a-e61b-44d9-88ed-5944d1962f5e"
	callbackHost = "127.0.0.1:53692"
	callbackPath = "/callback"
	redirectURL  = "http://localhost:53692/callback"

	scope = "org:create_api_key user:profile user:inference " +
		"user:sessions:claude_code user:mcp_servers user:file_upload"
)

func LoginWithAddress(ctx context.Context, presentAddress func(string)) error {
	return LoginWithRedirect(ctx, presentAddress, nil)
}

func LoginWithRedirect(
	ctx context.Context,
	presentAddress func(string),
	redirects <-chan string,
) error {
	token := util.NewToken()

	listener, err := callbackListener(ctx)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", callbackHost, err)
	}

	address := authoriseAddress(token)
	presentAddress(address)

	code, err := oauth.WaitForCode(ctx, listener, callbackPath, token, redirects)
	if err != nil {
		return err
	}

	credentials, err := exchange(ctx, code, token)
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

func authoriseAddress(token string) string {
	digest := sha256.Sum256([]byte(token))

	query := url.Values{
		"code":                  {"true"},
		"client_id":             {clientID},
		"response_type":         {"code"},
		"redirect_uri":          {redirectURL},
		"scope":                 {scope},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(digest[:])},
		"code_challenge_method": {"S256"},
		"state":                 {token},
	}

	return authoriseURL + "?" + query.Encode()
}

type tokenRequest struct {
	GrantType    string `json:"grant_type"`
	ClientID     string `json:"client_id"`
	Code         string `json:"code,omitempty"`
	State        string `json:"state,omitempty"`
	RedirectURI  string `json:"redirect_uri,omitempty"`
	CodeVerifier string `json:"code_verifier,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
}

func exchange(ctx context.Context, code string, verifier string) (*Credentials, error) {
	credentials, err := postToken(ctx, loginRequests, tokenRequest{
		GrantType:    "authorization_code",
		ClientID:     clientID,
		Code:         code,
		State:        verifier,
		RedirectURI:  redirectURL,
		CodeVerifier: verifier,
	})
	if err != nil {
		return nil, fmt.Errorf("exchange the code: %w", err)
	}

	return credentials, nil
}

func refreshToken(requests *req.Client, refresh string) (*Credentials, error) {
	return postToken(context.Background(), requests, tokenRequest{
		GrantType:    "refresh_token",
		ClientID:     clientID,
		RefreshToken: refresh,
	})
}

const authTimeout = 30 * time.Second

var loginRequests = req.New(authTimeout)

func postToken(ctx context.Context, requests *req.Client, body tokenRequest) (*Credentials, error) {
	var payload struct {
		Access    string `json:"access_token"`
		Refresh   string `json:"refresh_token"`
		ExpiresIn int64  `json:"expires_in"`
	}

	if err := requests.PostJSON(ctx, resolveTokenEndpoint(), body, &payload); err != nil {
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
