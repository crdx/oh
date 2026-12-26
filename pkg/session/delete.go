package session

import "os"

func Delete(directory string, name string) error {
	if err := validateName(name); err != nil {
		return err
	}

	heldLock, err := AcquireLock(directory, name)
	if err != nil {
		return err
	}
	defer func() { _ = heldLock.Release() }()

	return os.RemoveAll(BuildDir(directory, name))
}
