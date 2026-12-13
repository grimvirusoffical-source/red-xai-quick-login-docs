//go:build windows

package main

import (
	"errors"
	"os"
)

// takeLock: Windows hosts do not run the production store. Offline commands that change data refuse to run.
func takeLock(path, who string) (*os.File, error) {
	if who == "serve" {
		return nil, nil
	}
	return nil, errors.New(who + ": offline store changes are not supported on Windows")
}

func rootOwned(p string) error {
	return errors.New("offline owner changes are not supported on Windows")
}

func ensureLockDir(string) error { return nil }
