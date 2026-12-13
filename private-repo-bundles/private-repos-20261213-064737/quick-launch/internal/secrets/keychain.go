package secrets

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"strings"
)

// Keychain stores generic passwords in the macOS Keychain (service = Service, account = name).
// The value travels hex-encoded on the stdin of `security -i`, never in argv. Written on Linux and
// tested with a fake runner; UNTESTED on a real Mac.
type Keychain struct {
	Service string
	Bin     string
	Run     Runner
}

const exitNotFound = 44

func NewKeychain(r Runner) *Keychain {
	if r == nil {
		r = execRunner{}
	}
	return &Keychain{Service: "com.infectednation.quicklaunch", Bin: "/usr/bin/security", Run: r}
}

func (k *Keychain) Name() string { return "keychain" }

func q(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func (k *Keychain) Get(name string) ([]byte, error) {
	ctx, c := timeout()
	defer c()
	out, exit, err := k.Run.Run(ctx, nil, k.Bin, "find-generic-password", "-s", k.Service, "-a", name, "-w")
	defer Wipe(out)
	if err != nil {
		return nil, fmt.Errorf("secrets: running security: %w", err)
	}
	if exit == exitNotFound {
		return nil, ErrNotFound
	}
	if exit != 0 {
		return nil, fmt.Errorf("secrets: security exited %d", exit)
	}
	b, err := hex.DecodeString(strings.TrimSpace(string(out)))
	if err != nil || len(b) == 0 {
		return nil, fmt.Errorf("secrets: keychain item %q was not written by QuickLaunch", name)
	}
	return b, nil
}

func (k *Keychain) Set(name string, value []byte) error {
	var cmd bytes.Buffer
	fmt.Fprintf(&cmd, "add-generic-password -U -s %s -a %s -w %s\n", q(k.Service), q(name), q(hex.EncodeToString(value)))
	ctx, c := timeout()
	defer c()
	_, exit, err := k.Run.Run(ctx, cmd.Bytes(), k.Bin, "-i")
	Wipe(cmd.Bytes())
	if err != nil {
		return fmt.Errorf("secrets: running security: %w", err)
	}
	if exit != 0 {
		return fmt.Errorf("secrets: security exited %d", exit)
	}
	return nil
}

func (k *Keychain) Delete(name string) error {
	ctx, c := timeout()
	defer c()
	_, exit, err := k.Run.Run(ctx, nil, k.Bin, "delete-generic-password", "-s", k.Service, "-a", name)
	if err != nil {
		return fmt.Errorf("secrets: running security: %w", err)
	}
	if exit == exitNotFound {
		return ErrNotFound
	}
	if exit != 0 {
		return fmt.Errorf("secrets: security exited %d", exit)
	}
	return nil
}
