package browser

import (
	"os/exec"
	"time"
)

const launcherGrace = time.Second

func Open(address string) error {
	//nolint:gosec,noctx // the caller supplies a trusted address, and the browser outlives this call
	command := exec.Command("xdg-open", address)
	if err := command.Start(); err != nil {
		return err
	}

	outcome := make(chan error, 1)
	go func() { outcome <- command.Wait() }()

	select {
	case err := <-outcome:
		return err
	case <-time.After(launcherGrace):
		return nil
	}
}
