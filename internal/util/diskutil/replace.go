package diskutil

import (
	"os"
	"path/filepath"
)

func Replace(path string, data []byte) error {
	pendingFile, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(pendingFile.Name()) }()

	if _, err := pendingFile.Write(data); err != nil {
		_ = pendingFile.Close()
		return err
	}
	if err := pendingFile.Close(); err != nil {
		return err
	}

	return os.Rename(pendingFile.Name(), path)
}
