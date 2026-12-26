package anthropic

import (
	"errors"
	"fmt"
	"os"
	"time"

	"crdx.org/oh/internal/auth"
)

type Credentials = auth.AnthropicCredentials

func isStale(credentials *Credentials) bool {
	return time.Now().Add(refreshWindow).UnixMilli() >= credentials.ExpiresAt
}

func inherit(childCredentials *Credentials, parentCredentials *Credentials) {
	if childCredentials.Refresh == "" {
		childCredentials.Refresh = parentCredentials.Refresh
	}
}

func GetCredentialsPath() string {
	return auth.GetPath()
}

func LoadStoredCredentials() (*Credentials, error) {
	return loadCredentials(GetCredentialsPath())
}

func loadCredentials(path string) (*Credentials, error) {
	storedCredentials, err := auth.Load(path)
	if errors.Is(err, os.ErrNotExist) || err == nil && storedCredentials.Anthropic == nil {
		return nil, fmt.Errorf(auth.NotLoggedIn, "Anthropic")
	}
	if err != nil {
		return nil, err
	}

	return storedCredentials.Anthropic, nil
}

func saveCredentials(path string, credentials *Credentials) error {
	return auth.Update(path, func(storedCredentials *auth.Credentials) error {
		if storedCredentials.Anthropic != nil {
			inherit(credentials, storedCredentials.Anthropic)
		}
		storedCredentials.Anthropic = credentials
		return nil
	})
}
