package util

import (
	"errors"
	"path/filepath"
)

func ValidateDenyEntry(entry string) error {
	if !filepath.IsAbs(entry) {
		return errors.New("deny entries are absolute paths; name patterns are no longer supported")
	}
	return nil
}
