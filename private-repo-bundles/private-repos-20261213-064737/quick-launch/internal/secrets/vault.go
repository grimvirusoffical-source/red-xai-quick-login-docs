package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"golang.org/x/crypto/argon2"
)

// Vault is the encrypted-file backend. The whole name->value map is one AES-256-GCM blob, so the
// file shows neither names nor values. A fresh nonce is used on every write.
type Vault struct {
	path    string // vault.json
	keyPath string // device key (device mode only)
	pass    []byte // passphrase mode
	mu      sync.Mutex
}

type vaultFile struct {
	V     int    `json:"v"`
	KDF   string `json:"kdf"` // "argon2id" | "device-key"
	Salt  []byte `json:"salt,omitempty"`
	T     uint32 `json:"t,omitempty"`
	M     uint32 `json:"m,omitempty"`
	P     uint8  `json:"p,omitempty"`
	Check []byte `json:"check"` // GCM of a constant: tells "wrong key" from "corrupt"
	Nonce []byte `json:"nonce"`
	Data  []byte `json:"data"`
}

const vaultAAD = "quicklaunch-vault-v1"

// Argon2id parameters (64 MiB, 3 passes).
var argonT, argonM, argonP uint32 = 3, 64 * 1024, 4

// NewVault opens (or will create) a vault. pass may be nil for device-key mode.
func NewVault(dir string, pass []byte) (*Vault, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(dir); err == nil && st.Mode().Perm()&0o077 != 0 {
			if err := os.Chmod(dir, 0o700); err != nil {
				return nil, fmt.Errorf("secrets: %s is readable by others and cannot be fixed: %w", dir, err)
			}
		}
	}
	return &Vault{path: filepath.Join(dir, "vault.json"), keyPath: filepath.Join(dir, "device.key"), pass: pass}, nil
}

func (v *Vault) Name() string { return "file" }

// Mode reports "argon2id" or "device-key" for an existing vault, or what a new one would use.
func (v *Vault) Mode() string {
	if f, err := v.read(); err == nil && f != nil {
		return f.KDF
	}
	if len(v.pass) > 0 {
		return "argon2id"
	}
	return "device-key"
}

func (v *Vault) read() (*vaultFile, error) {
	b, err := os.ReadFile(v.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(v.path); err == nil && st.Mode().Perm()&0o077 != 0 {
			return nil, fmt.Errorf("secrets: %s is readable by other users; run chmod 600 on it", v.path)
		}
	}
	var f vaultFile
	if err := json.Unmarshal(b, &f); err != nil || f.V != 1 {
		return nil, errors.New("secrets: the vault file is damaged")
	}
	return &f, nil
}

func (v *Vault) deviceKey(create bool) ([]byte, error) {
	b, err := os.ReadFile(v.keyPath)
	if err == nil {
		if runtime.GOOS != "windows" {
			if st, _ := os.Stat(v.keyPath); st != nil && st.Mode().Perm()&0o077 != 0 {
				return nil, fmt.Errorf("secrets: %s is readable by other users", v.keyPath)
			}
		}
		k, err := unprotect(b)
		if err != nil || len(k) != 32 {
			return nil, errors.New("secrets: the device key cannot be read")
		}
		return k, nil
	}
	if !errors.Is(err, fs.ErrNotExist) || !create {
		return nil, ErrLocked
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	pb, err := protect(k)
	if err != nil {
		return nil, err
	}
	if err := writeAtomic(v.keyPath, pb); err != nil {
		return nil, err
	}
	return k, nil
}

func (v *Vault) key(f *vaultFile) ([]byte, error) {
	switch f.KDF {
	case "argon2id":
		if len(v.pass) == 0 {
			return nil, ErrLocked
		}
		return argon2.IDKey(v.pass, f.Salt, f.T, f.M, f.P, 32), nil
	case "device-key":
		return v.deviceKey(false)
	}
	return nil, errors.New("secrets: unknown vault key mode")
}

func seal(key, plain, aad []byte) (nonce, ct []byte, err error) {
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, err
	}
	g, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, nil, err
	}
	nonce = make([]byte, g.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, err
	}
	ct = g.Seal(nil, nonce, plain, aad)
	return nonce, ct, nil
}

func open(key, nonce, ct, aad []byte) ([]byte, error) {
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	if len(nonce) != g.NonceSize() {
		return nil, errors.New("bad nonce")
	}
	return g.Open(nil, nonce, ct, aad)
}

// checkBlob is nonce||ct of a constant, so a wrong key is reported as locked, not damaged.
func checkBlob(key []byte) ([]byte, error) {
	n, ct, err := seal(key, []byte("ok"), []byte(vaultAAD+"/check"))
	if err != nil {
		return nil, err
	}
	return append(n, ct...), nil
}

func verifyCheck(key, blob []byte) bool {
	if len(blob) < 12 {
		return false
	}
	p, err := open(key, blob[:12], blob[12:], []byte(vaultAAD+"/check"))
	return err == nil && subtle.ConstantTimeCompare(p, []byte("ok")) == 1
}

func (v *Vault) loadMap() (map[string][]byte, *vaultFile, []byte, error) {
	f, err := v.read()
	if err != nil {
		return nil, nil, nil, err
	}
	if f == nil {
		return map[string][]byte{}, nil, nil, nil
	}
	k, err := v.key(f)
	if err != nil {
		return nil, nil, nil, err
	}
	if !verifyCheck(k, f.Check) {
		Wipe(k)
		return nil, nil, nil, ErrLocked
	}
	p, err := open(k, f.Nonce, f.Data, []byte(vaultAAD))
	if err != nil {
		Wipe(k)
		return nil, nil, nil, errors.New("secrets: the vault file is damaged (authentication failed)")
	}
	m := map[string][]byte{}
	err = json.Unmarshal(p, &m)
	Wipe(p)
	if err != nil {
		Wipe(k)
		return nil, nil, nil, errors.New("secrets: the vault file is damaged")
	}
	return m, f, k, nil
}

func (v *Vault) saveMap(m map[string][]byte, f *vaultFile, k []byte) error {
	if f == nil {
		f = &vaultFile{V: 1}
		if len(v.pass) > 0 {
			f.KDF, f.T, f.M, f.P = "argon2id", argonT, argonM, uint8(argonP)
			f.Salt = make([]byte, 16)
			if _, err := rand.Read(f.Salt); err != nil {
				return err
			}
			k = argon2.IDKey(v.pass, f.Salt, f.T, f.M, f.P, 32)
		} else {
			f.KDF = "device-key"
			var err error
			if k, err = v.deviceKey(true); err != nil {
				return err
			}
		}
		var err error
		if f.Check, err = checkBlob(k); err != nil {
			return err
		}
	}
	p, err := json.Marshal(m)
	if err != nil {
		return err
	}
	n, ct, err := seal(k, p, []byte(vaultAAD))
	Wipe(p)
	if err != nil {
		return err
	}
	f.Nonce, f.Data = n, ct
	b, _ := json.Marshal(f)
	return writeAtomic(v.path, b)
}

func wipeMap(m map[string][]byte) {
	for _, b := range m {
		Wipe(b)
	}
}

func (v *Vault) Get(name string) ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	m, _, k, err := v.loadMap()
	if err != nil {
		return nil, err
	}
	Wipe(k)
	defer wipeMap(m)
	val, ok := m[name]
	if !ok {
		return nil, ErrNotFound
	}
	return append([]byte(nil), val...), nil
}

func (v *Vault) Set(name string, value []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	m, f, k, err := v.loadMap()
	if err != nil {
		return err
	}
	defer wipeMap(m)
	m[name] = append([]byte(nil), value...)
	err = v.saveMap(m, f, k)
	Wipe(k)
	return err
}

func (v *Vault) Delete(name string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	m, f, k, err := v.loadMap()
	if err != nil {
		return err
	}
	defer wipeMap(m)
	defer Wipe(k)
	if _, ok := m[name]; !ok {
		return ErrNotFound
	}
	delete(m, name)
	return v.saveMap(m, f, k)
}

// Rekey re-encrypts the vault under a new passphrase (nil = device key).
func (v *Vault) Rekey(newPass []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	m, _, k, err := v.loadMap()
	if err != nil {
		return err
	}
	Wipe(k)
	defer wipeMap(m)
	v.pass = newPass
	if err := v.saveMap(m, nil, nil); err != nil {
		return err
	}
	if len(newPass) > 0 {
		os.Remove(v.keyPath) // the device key is no longer needed
	}
	return nil
}
