//go:build unix

package corpus

import (
	"os"

	"golang.org/x/sys/unix"
)

func lockStorage(file *os.File) error {
	return unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
}

func unlockStorage(file *os.File) error {
	return unix.Flock(int(file.Fd()), unix.LOCK_UN)
}
