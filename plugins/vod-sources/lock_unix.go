//go:build !windows

package main

import (
	"os"

	"golang.org/x/sys/unix"
)

func lockStateFile(f *os.File) error {
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX)
		if err != unix.EINTR {
			return err
		}
	}
}
