package config

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func lockMountedSettings(file *os.File) error {
	// This lock belongs to the open file description and is released on close.
	err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return fmt.Errorf("%w: another process is saving the mounted config", ErrLocked)
	}
	return err
}
