package launcher

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// The launcher has a random device id, made once and kept in its data folder. It is sent to the store so a
// device ban can be enforced when someone installs or updates apps. It is not derived from the hardware and
// carries no personal data. Deleting the file gives the computer a new id: a device ban slows someone
// down, it does not stop a determined person (docs/MODERATION.md says so).

var deviceIDs sync.Map // dir -> id

// DeviceID returns the id for this launcher folder, creating it on first use. It returns "" if the folder
// cannot be written; the store then falls back to the address check only.
func DeviceID(dir string) string {
	if v, ok := deviceIDs.Load(dir); ok {
		return v.(string)
	}
	path := filepath.Join(dir, "device-id")
	if b, err := os.ReadFile(path); err == nil {
		if id := strings.TrimSpace(string(b)); validDeviceID(id) {
			deviceIDs.Store(dir, id)
			return id
		}
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return ""
	}
	id := hex.EncodeToString(raw[:])
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ""
	}
	if err := writeFileAtomic(path, []byte(id+"\n"), 0o600); err != nil {
		return ""
	}
	deviceIDs.Store(dir, id)
	return id
}

func validDeviceID(s string) bool {
	if len(s) != 32 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// DeviceID is this launcher's device id.
func (l *Launcher) DeviceID() string { return DeviceID(l.Dir) }
