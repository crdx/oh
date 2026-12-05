package opencodego

import (
	"errors"
	"fmt"
	"os"

	"crdx.org/oh/internal/auth"
)

func CredentialsPath() string {
	return auth.Path()
}

func SaveKey(key string) error {
	return SaveKeyAt(CredentialsPath(), key)
}

func SaveKeyAt(path string, key string) error {
	return auth.SaveOpenCodeGoKey(path, key)
}

func StoredKey() (string, error) {
	return StoredKeyAt(CredentialsPath())
}

func StoredKeyAt(path string) (string, error) {
	credentials, err := auth.Load(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf(auth.NotLoggedIn, "OpenCode Go")
	}
	if err != nil {
		return "", err
	}
	if credentials.OpenCodeGo == nil || credentials.OpenCodeGo.APIKey == "" {
		return "", fmt.Errorf(auth.NotLoggedIn, "OpenCode Go")
	}

	return credentials.OpenCodeGo.APIKey, nil
}
