package opencodego

import (
	"errors"
	"fmt"
	"os"

	"crdx.org/oh/internal/auth"
)

func GetCredentialsPath() string {
	return auth.GetPath()
}

func SaveKey(key string) error {
	return SaveKeyAt(GetCredentialsPath(), key)
}

func SaveKeyAt(path string, key string) error {
	return auth.SaveOpenCodeGoKey(path, key)
}

func ReadStoredKey() (string, error) {
	return ReadStoredKeyAt(GetCredentialsPath())
}

func ReadStoredKeyAt(path string) (string, error) {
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
