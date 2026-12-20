package codex

import (
	"sync"
	"time"

	"crdx.org/oh/internal/auth"
	"crdx.org/oh/internal/oauth"
	"crdx.org/oh/internal/req"
	"crdx.org/oh/pkg/wire/openai/responses"
)

const refreshWindow = 5 * time.Minute

type Token = responses.Token

type TokenSource = responses.TokenSource

func Static(access string, accountID string) TokenSource {
	return static{token: Token{Access: access, AccountID: accountID}}
}

type static struct {
	token Token
}

func (self static) Token() (Token, error) {
	return self.token, nil
}

func StoredCredentials() TokenSource {
	return &credentialStore{path: CredentialsPath(), requests: req.New(authTimeout)}
}

func StoredCredentialsAt(path string) TokenSource {
	return &credentialStore{path: path, requests: req.New(authTimeout)}
}

type credentialStore struct {
	path        string
	requests    *req.Client
	mutex       sync.Mutex
	credentials *Credentials
}

func (self *credentialStore) Token() (Token, error) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	if self.credentials == nil {
		credentials, err := loadCredentials(self.path)
		if err != nil {
			return Token{}, err
		}

		self.credentials = credentials
	}

	if stale(self.credentials) {
		if err := self.refresh(); err != nil {
			return Token{}, err
		}
	}

	return Token{
		Access:    self.credentials.Access,
		AccountID: self.credentials.AccountID,
	}, nil
}

func (self *credentialStore) ObserveHTTP(observer req.Observer) {
	self.requests.Observe(observer)
}

func (self *credentialStore) refresh() error {
	credentials, err := oauth.Refresh(self.path, self.requests, credentialSlot)
	if err != nil {
		return err
	}

	self.credentials = credentials
	return nil
}

var credentialSlot = oauth.Slot[Credentials]{
	Provider:     "ChatGPT",
	Field:        func(everyCredential *auth.Credentials) **Credentials { return &everyCredential.Codex },
	IsStale:      stale,
	RefreshToken: func(credentials *Credentials) string { return credentials.Refresh },
	Refresh:      refreshToken,
	Inherit:      inherit,
}
