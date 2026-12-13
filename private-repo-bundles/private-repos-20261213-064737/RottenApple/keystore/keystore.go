// Package keystore keeps small secrets (the developer's Ed25519 signing key) out of loose files
// where it can. Two backends:
//
//   - KeychainStore: the macOS Keychain, through /usr/bin/security. UNTESTED on a real Mac: it was
//     written on Linux, where only the command construction and parsing are tested, with a fake
//     command runner. Treat it as unverified until someone runs `ql doctor` and a sign round trip
//     on a Mac.
//   - FileStore: one 0600 file per secret in a 0700 directory. This is the fallback on Linux and
//     Windows. It is NOT encrypted at rest; it relies on file permissions (checked on Unix, not
//     enforceable on Windows). Anyone who can read your files can read these.
//
// Secrets are never logged, printed or included in error text by this package.
package keystore

import (
	"errors"
	"fmt"
	"regexp"
	"runtime"
)

// Store is a named-secret store.
type Store interface {
	// Get returns the secret, or ErrNotFound.
	Get(name string) ([]byte, error)
	// Set stores or replaces the secret.
	Set(name string, secret []byte) error
	// Delete removes the secret; deleting a missing secret is ErrNotFound.
	Delete(name string) error
	// Backend names the implementation ("file" or "keychain"), for ql doctor.
	Backend() string
}

var (
	ErrNotFound    = errors.New("keystore: no such secret")
	ErrUnsupported = errors.New("keystore: this backend is not available on " + runtime.GOOS)
)

// MaxSecret is the largest secret accepted.
const MaxSecret = 4096

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// ValidName reports whether name is a legal secret name.
func ValidName(name string) error {
	if !nameRe.MatchString(name) || name == "." || name == ".." {
		return fmt.Errorf("keystore: bad name %q (use 1-64 of a-z 0-9 . _ -, starting with a letter or digit)", name)
	}
	return nil
}

func validSecret(secret []byte) error {
	if len(secret) == 0 || len(secret) > MaxSecret {
		return fmt.Errorf("keystore: a secret must be 1 to %d bytes", MaxSecret)
	}
	return nil
}

// Open picks a backend. kind is "auto" (Keychain on macOS, file elsewhere), "file" or "keychain".
// dir is the FileStore directory ("" = the default under the user's config directory).
func Open(kind, dir string) (Store, error) {
	switch kind {
	case "", "auto":
		if runtime.GOOS == "darwin" {
			return NewSystemKeychain("com.rotten-apple.ql")
		}
		return NewFileStore(dir)
	case "file":
		return NewFileStore(dir)
	case "keychain":
		return NewSystemKeychain("com.rotten-apple.ql")
	}
	return nil, fmt.Errorf("keystore: unknown backend %q (use auto, file or keychain)", kind)
}

// wipe zeroes b (best effort: Go may have copied it).
func wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
