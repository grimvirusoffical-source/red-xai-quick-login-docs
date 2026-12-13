package secrets

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// Options pick the backend and where files live.
type Options struct {
	Dir        string // config dir for the index and the file vault
	Backend    string // auto | keychain | wincred | secretservice | file
	Passphrase []byte // file backend only
}

// DefaultDir is <user config dir>/QuickLaunch.
func DefaultDir() (string, error) {
	if d := os.Getenv("QUICKLAUNCH_HOME"); d != "" {
		return d, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "QuickLaunch"), nil
}

// Open returns the store.
func Open(o Options) (*Store, error) {
	if o.Dir == "" {
		d, err := DefaultDir()
		if err != nil {
			return nil, err
		}
		o.Dir = d
	}
	if o.Backend == "" {
		o.Backend = os.Getenv("QUICKLAUNCH_SECRET_BACKEND")
	}
	if o.Passphrase == nil {
		if p := os.Getenv("QUICKLAUNCH_PASSPHRASE"); p != "" {
			o.Passphrase = []byte(p)
		}
	}
	kind := o.Backend
	if kind == "" || kind == "auto" {
		switch {
		case runtime.GOOS == "darwin":
			kind = "keychain"
		case runtime.GOOS == "windows":
			kind = "wincred"
		case SecretServiceAvailable():
			kind = "secretservice"
		default:
			kind = "file"
		}
	}
	var b Backend
	var err error
	switch kind {
	case "keychain":
		if runtime.GOOS != "darwin" {
			return nil, ErrUnsupported
		}
		b = NewKeychain(nil)
	case "wincred":
		b, err = NewWinCred()
	case "secretservice":
		b = NewSecretService(nil)
	case "file":
		b, err = NewVault(filepath.Join(o.Dir, "vault"), o.Passphrase)
	default:
		return nil, fmt.Errorf("secrets: unknown backend %q", kind)
	}
	if err != nil {
		return nil, err
	}
	return New(b, filepath.Join(o.Dir, "secrets-index.json")), nil
}

// VaultOf returns the file vault behind a store, or nil.
func (s *Store) VaultOf() *Vault { v, _ := s.b.(*Vault); return v }
