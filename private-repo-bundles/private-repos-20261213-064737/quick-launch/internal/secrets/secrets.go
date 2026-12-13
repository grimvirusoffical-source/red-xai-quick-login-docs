// Package secrets is QuickLaunch's local credential store. Values never leave this machine, are
// never written in plain text, and are never printed or logged by this package.
//
// Backends, picked automatically (override with QUICKLAUNCH_SECRET_BACKEND):
//
//   - keychain      macOS Keychain, through /usr/bin/security -i (value on stdin, never argv).
//   - wincred       Windows Credential Manager (CredWriteW/CredReadW/CredDeleteW).
//   - secretservice Linux Secret Service (GNOME Keyring, KWallet) through secret-tool; value on stdin.
//   - file          AES-256-GCM encrypted vault file (mode 0600, directory 0700). The key is derived
//     from a passphrase with Argon2id when QUICKLAUNCH_PASSPHRASE is set (or the vault was created
//     with one), otherwise it is a random 256-bit device key kept in a separate 0600 file
//     (protected with DPAPI on Windows). The device-key mode protects against the vault file being
//     copied, committed or read on its own; it does not protect against malware running as you.
//
// OS backends are only reached on their own OS; on Linux CI they are tested with fake runners.
package secrets

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"time"
)

var (
	ErrNotFound    = errors.New("secrets: no such secret")
	ErrUnsupported = errors.New("secrets: backend not available on this system")
	ErrLocked      = errors.New("secrets: the vault is locked (wrong or missing passphrase)")
)

// MaxSecret is the largest value accepted (bytes).
const MaxSecret = 16 << 10

var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// ValidName reports whether name may be used.
func ValidName(name string) error {
	if !nameRe.MatchString(name) {
		return fmt.Errorf("secrets: bad name %q (1-128 of A-Z a-z 0-9 . _ -, starting with a letter or digit)", name)
	}
	return nil
}

func validValue(v []byte) error {
	if len(v) == 0 || len(v) > MaxSecret {
		return fmt.Errorf("secrets: a value must be 1 to %d bytes", MaxSecret)
	}
	return nil
}

// Info is what may be shown about a secret: never the value.
type Info struct {
	Name      string    `json:"name"`
	Backend   string    `json:"backend"`
	Length    int       `json:"length"`
	Category  string    `json:"category,omitempty"`
	Note      string    `json:"note,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Backend is one raw store of name -> value.
type Backend interface {
	Name() string
	Get(name string) ([]byte, error)
	Set(name string, value []byte) error
	Delete(name string) error
}

// Store wraps a backend with a metadata index (names, lengths, times; never values).
type Store struct {
	b   Backend
	idx *index
}

// New makes a Store over a backend with its index file at indexPath.
func New(b Backend, indexPath string) *Store { return &Store{b: b, idx: &index{path: indexPath}} }

// Backend names the backend in use.
func (s *Store) Backend() string { return s.b.Name() }

// Get returns the value. Callers must not print it.
func (s *Store) Get(name string) ([]byte, error) {
	if err := ValidName(name); err != nil {
		return nil, err
	}
	return s.b.Get(name)
}

// SetOptions carries optional metadata.
type SetOptions struct{ Category, Note string }

// Set stores or replaces a value.
func (s *Store) Set(name string, value []byte, o SetOptions) error {
	if err := ValidName(name); err != nil {
		return err
	}
	if err := validValue(value); err != nil {
		return err
	}
	if err := s.b.Set(name, value); err != nil {
		return err
	}
	return s.idx.update(func(m map[string]*Info) {
		now := time.Now().UTC().Truncate(time.Second)
		in := m[name]
		if in == nil {
			in = &Info{Name: name, CreatedAt: now}
			m[name] = in
		}
		in.Backend, in.Length, in.UpdatedAt = s.b.Name(), len(value), now
		if o.Category != "" {
			in.Category = o.Category
		}
		if o.Note != "" {
			in.Note = o.Note
		}
	})
}

// Delete removes a value.
func (s *Store) Delete(name string) error {
	if err := ValidName(name); err != nil {
		return err
	}
	err := s.b.Delete(name)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	var had bool
	ierr := s.idx.update(func(m map[string]*Info) { _, had = m[name]; delete(m, name) })
	if ierr != nil {
		return ierr
	}
	if err != nil && !had {
		return ErrNotFound
	}
	return nil
}

// List returns metadata, sorted by name.
func (s *Store) List() ([]Info, error) {
	m, err := s.idx.load()
	if err != nil {
		return nil, err
	}
	out := make([]Info, 0, len(m))
	for _, v := range m {
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Fingerprint is a short SHA-256 prefix of a value, for "does it match" checks without showing it.
func Fingerprint(v []byte) string {
	h := sha256.Sum256(v)
	return hex.EncodeToString(h[:4])
}

// Wipe zeroes b (best effort).
func Wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
