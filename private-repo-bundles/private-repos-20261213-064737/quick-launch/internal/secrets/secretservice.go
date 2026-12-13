package secrets

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
)

// SecretService stores values in the Linux Secret Service (GNOME Keyring / KWallet) through
// secret-tool. The value goes on stdin; lookup output is captured and never forwarded.
type SecretService struct {
	Bin string
	Run Runner
}

func NewSecretService(r Runner) *SecretService {
	if r == nil {
		r = execRunner{}
	}
	return &SecretService{Bin: "secret-tool", Run: r}
}

func (s *SecretService) Name() string { return "secretservice" }

// SecretServiceAvailable is true when secret-tool exists and a session bus is reachable.
func SecretServiceAvailable() bool {
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		return false
	}
	p, err := exec.LookPath("secret-tool")
	if err != nil {
		return false
	}
	ctx, c := context.WithTimeout(context.Background(), 5e9)
	defer c()
	// a lookup of an item that cannot exist: exit 1 means "service answered, nothing found"
	err = exec.CommandContext(ctx, p, "lookup", "app", "quicklaunch", "probe", "none").Run()
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode() == 1
	}
	return err == nil
}

func (s *SecretService) attrs(name string) []string {
	return []string{"app", "quicklaunch", "name", name}
}

func (s *SecretService) Get(name string) ([]byte, error) {
	ctx, c := timeout()
	defer c()
	out, exit, err := s.Run.Run(ctx, nil, s.Bin, append([]string{"lookup"}, s.attrs(name)...)...)
	if err != nil {
		return nil, fmt.Errorf("secrets: running secret-tool: %w", err)
	}
	if exit != 0 || len(out) == 0 {
		return nil, ErrNotFound
	}
	return bytes.TrimSuffix(out, []byte("\n")), nil
}

func (s *SecretService) Set(name string, value []byte) error {
	ctx, c := timeout()
	defer c()
	args := append([]string{"store", "--label=QuickLaunch: " + name}, s.attrs(name)...)
	_, exit, err := s.Run.Run(ctx, value, s.Bin, args...)
	if err != nil {
		return fmt.Errorf("secrets: running secret-tool: %w", err)
	}
	if exit != 0 {
		return fmt.Errorf("secrets: secret-tool exited %d", exit)
	}
	return nil
}

func (s *SecretService) Delete(name string) error {
	if _, err := s.Get(name); err != nil {
		return err
	}
	ctx, c := timeout()
	defer c()
	_, exit, err := s.Run.Run(ctx, nil, s.Bin, append([]string{"clear"}, s.attrs(name)...)...)
	if err != nil {
		return fmt.Errorf("secrets: running secret-tool: %w", err)
	}
	if exit != 0 {
		return fmt.Errorf("secrets: secret-tool exited %d", exit)
	}
	return nil
}
