package keystore

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
)

// FileStore stores each secret in <dir>/<name>.key (mode 0600) inside a 0700 directory. Not
// encrypted. A file or directory that other users can read is refused on Unix.
type FileStore struct{ dir string }

// DefaultDir is where FileStore keeps secrets when no directory is given.
func DefaultDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("keystore: no config directory: %w", err)
	}
	return filepath.Join(base, "rotten-apple", "keys"), nil
}

// NewFileStore opens (and creates, mode 0700) the directory.
func NewFileStore(dir string) (*FileStore, error) {
	if dir == "" {
		d, err := DefaultDir()
		if err != nil {
			return nil, err
		}
		dir = d
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("keystore: %w", err)
	}
	fs := &FileStore{dir: dir}
	if err := fs.checkDir(); err != nil {
		return nil, err
	}
	return fs, nil
}

func (f *FileStore) Backend() string { return "file" }

// Dir returns the directory.
func (f *FileStore) Dir() string { return f.dir }

func (f *FileStore) path(name string) (string, error) {
	if err := ValidName(name); err != nil {
		return "", err
	}
	return filepath.Join(f.dir, name+".key"), nil
}

func (f *FileStore) checkDir() error {
	if runtime.GOOS == "windows" {
		return nil // permission bits mean nothing there; documented in the package comment
	}
	st, err := os.Stat(f.dir)
	if err != nil {
		return fmt.Errorf("keystore: %w", err)
	}
	if !st.IsDir() {
		return fmt.Errorf("keystore: %s is not a directory", f.dir)
	}
	if st.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("keystore: %s is accessible to other users (mode %o); run: chmod 700 %s", f.dir, st.Mode().Perm(), f.dir)
	}
	return nil
}

func (f *FileStore) Get(name string) ([]byte, error) {
	p, err := f.path(name)
	if err != nil {
		return nil, err
	}
	if err := f.checkDir(); err != nil {
		return nil, err
	}
	fi, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("keystore: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("keystore: %s is not a regular file", p)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("keystore: %s is accessible to other users (mode %o); run: chmod 600 %s", p, fi.Mode().Perm(), p)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("keystore: %w", err)
	}
	return b, nil
}

// Set writes atomically: a temp file in the same directory, mode 0600 from the start, then rename.
func (f *FileStore) Set(name string, secret []byte) error {
	p, err := f.path(name)
	if err != nil {
		return err
	}
	if err := validSecret(secret); err != nil {
		return err
	}
	if err := f.checkDir(); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(f.dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("keystore: %w", err)
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil && runtime.GOOS != "windows" {
		tmp.Close()
		return fmt.Errorf("keystore: %w", err)
	}
	if _, err := tmp.Write(secret); err != nil {
		tmp.Close()
		return fmt.Errorf("keystore: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("keystore: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("keystore: %w", err)
	}
	if err := os.Rename(tmp.Name(), p); err != nil {
		return fmt.Errorf("keystore: %w", err)
	}
	return nil
}

func (f *FileStore) Delete(name string) error {
	p, err := f.path(name)
	if err != nil {
		return err
	}
	if err := os.Remove(p); errors.Is(err, fs.ErrNotExist) {
		return ErrNotFound
	} else if err != nil {
		return fmt.Errorf("keystore: %w", err)
	}
	return nil
}
