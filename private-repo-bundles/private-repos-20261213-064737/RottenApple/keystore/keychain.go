package keystore

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// Runner runs a command. The real one (darwin only) executes /usr/bin/security; tests use a fake.
type Runner interface {
	// Run executes name with args, feeding stdin, and returns stdout and the exit code. A non-zero
	// exit code is not an error: err is only for "could not run at all".
	Run(ctx context.Context, stdin string, name string, args ...string) (stdout string, exit int, err error)
}

// securityBin is the only program the Keychain backend runs.
const securityBin = "/usr/bin/security"

// exitItemNotFound is what `security` returns for "The specified item could not be found".
const exitItemNotFound = 44

// KeychainStore keeps secrets as generic passwords in the macOS Keychain (service = Service,
// account = the secret name). UNTESTED on a real Mac. The secret travels as hex on the stdin of
// `security -i`, never on a command line (argv is visible to other processes); `find` prints the
// secret on stdout, which this code captures and never forwards.
type KeychainStore struct {
	Service string
	Run     Runner
}

// NewKeychainStore builds a KeychainStore over any Runner (for tests).
func NewKeychainStore(service string, r Runner) *KeychainStore {
	return &KeychainStore{Service: service, Run: r}
}

func (k *KeychainStore) Backend() string { return "keychain" }

func (k *KeychainStore) timeout() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 30*time.Second)
}

// quoteArg quotes one argument for the `security -i` command language (double quotes, with \ and
// " escaped). Names and the service id are validated, so this is defence in depth.
func quoteArg(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}

func (k *KeychainStore) check(name string) error {
	if err := ValidName(name); err != nil {
		return err
	}
	if k.Service == "" || strings.ContainsAny(k.Service, "\"\\\n\r\x00") {
		return fmt.Errorf("keystore: bad keychain service name")
	}
	return nil
}

func (k *KeychainStore) Get(name string) ([]byte, error) {
	if err := k.check(name); err != nil {
		return nil, err
	}
	ctx, cancel := k.timeout()
	defer cancel()
	out, exit, err := k.Run.Run(ctx, "", securityBin, "find-generic-password", "-s", k.Service, "-a", name, "-w")
	if err != nil {
		return nil, fmt.Errorf("keystore: running security: %w", err)
	}
	switch exit {
	case 0:
	case exitItemNotFound:
		return nil, ErrNotFound
	default:
		return nil, fmt.Errorf("keystore: security exited with status %d", exit)
	}
	b, err := hex.DecodeString(strings.TrimSpace(out))
	if err != nil || len(b) == 0 {
		return nil, fmt.Errorf("keystore: the keychain item %q was not stored by this tool", name)
	}
	return b, nil
}

func (k *KeychainStore) Set(name string, secret []byte) error {
	if err := k.check(name); err != nil {
		return err
	}
	if err := validSecret(secret); err != nil {
		return err
	}
	var cmd bytes.Buffer
	hexSecret := hex.EncodeToString(secret)
	fmt.Fprintf(&cmd, "add-generic-password -U -s %s -a %s -w %s\n", quoteArg(k.Service), quoteArg(name), quoteArg(hexSecret))
	ctx, cancel := k.timeout()
	defer cancel()
	_, exit, err := k.Run.Run(ctx, cmd.String(), securityBin, "-i")
	wipe(cmd.Bytes())
	if err != nil {
		return fmt.Errorf("keystore: running security: %w", err)
	}
	if exit != 0 {
		return fmt.Errorf("keystore: security exited with status %d", exit)
	}
	return nil
}

func (k *KeychainStore) Delete(name string) error {
	if err := k.check(name); err != nil {
		return err
	}
	ctx, cancel := k.timeout()
	defer cancel()
	_, exit, err := k.Run.Run(ctx, "", securityBin, "delete-generic-password", "-s", k.Service, "-a", name)
	if err != nil {
		return fmt.Errorf("keystore: running security: %w", err)
	}
	switch exit {
	case 0:
		return nil
	case exitItemNotFound:
		return ErrNotFound
	}
	return fmt.Errorf("keystore: security exited with status %d", exit)
}
