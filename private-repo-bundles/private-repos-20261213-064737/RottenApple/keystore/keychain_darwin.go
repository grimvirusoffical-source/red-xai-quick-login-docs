//go:build darwin

package keystore

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
)

// execRunner runs real commands. UNTESTED on a real Mac (written and compiled on Linux).
type execRunner struct{}

func (execRunner) Run(ctx context.Context, stdin string, name string, args ...string) (string, int, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = bytes.NewBufferString(stdin)
	var out bytes.Buffer
	cmd.Stdout = &out
	// stderr is dropped on purpose: it can echo parts of the command.
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return out.String(), ee.ExitCode(), nil
	}
	if err != nil {
		return "", -1, err
	}
	return out.String(), 0, nil
}

// NewSystemKeychain returns the macOS Keychain backend.
func NewSystemKeychain(service string) (Store, error) {
	return NewKeychainStore(service, execRunner{}), nil
}
