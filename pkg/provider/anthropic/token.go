package anthropic

import (
	"sync"
	"time"

	"crdx.org/oh/internal/auth"
	"crdx.org/oh/internal/oauth"
	"crdx.org/oh/internal/req"
	"crdx.org/oh/pkg/wire/anthropic/messages"
)

const refreshWindow = 5 * time.Minute

type TokenSource = messages.TokenSource

func Static(access string) TokenSource {
	return static{token: access}
}

type static struct {
	token string
}

func (self static) Token() (string, error) {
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

func (self *credentialStore) Token() (string, error) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	if self.credentials == nil {
		credentials, err := loadCredentials(self.path)
		if err != nil {
			return "", err
		}

		self.credentials = credentials
	}

	if stale(self.credentials) {
		if err := self.refresh(); err != nil {
			return "", err
		}
	}

	return self.credentials.Access, nil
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
	Provider:     "Anthropic",
	Field:        func(everyCredential *auth.Credentials) **Credentials { return &everyCredential.Anthropic },
	IsStale:      stale,
	RefreshToken: func(credentials *Credentials) string { return credentials.Refresh },
	Refresh:      refreshToken,
	Inherit:      inherit,
}
