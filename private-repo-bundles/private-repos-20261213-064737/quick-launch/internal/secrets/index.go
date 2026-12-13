package secrets

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// index keeps metadata only. It is a plain JSON file (0600): names, lengths and times are not secret.
type index struct {
	path string
	mu   sync.Mutex
}

func (x *index) load() (map[string]*Info, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.loadLocked()
}

func (x *index) loadLocked() (map[string]*Info, error) {
	m := map[string]*Info{}
	b, err := os.ReadFile(x.path)
	if errors.Is(err, fs.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return m, nil
}

func (x *index) update(fn func(map[string]*Info)) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	m, err := x.loadLocked()
	if err != nil {
		return err
	}
	fn(m)
	b, _ := json.MarshalIndent(m, "", "  ")
	return writeAtomic(x.path, b)
}

// writeAtomic writes a 0600 file through a temp file and rename, creating a 0700 parent.
func writeAtomic(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_ = tmp.Chmod(0o600)
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
