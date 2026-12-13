package engine

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"quicklaunch/internal/storeapi"

	"rottenapple/devicekey"
)

// The store only accepts uploads signed by a registered device of the team (ra-core devices.go; admins
// and owners are exempt). QuickLaunch keeps a software Ed25519 device key in the secret store. The Secure
// Enclave signer in rottenapple is a stub, so Macs use the software key too for now.

// UploadDevice returns this computer's upload-signing key, creating it once.
func (e *Engine) UploadDevice() (devicekey.Software, error) {
	h, err := e.secret(SecUploadKey)
	if err != nil {
		return devicekey.Software{}, err
	}
	if h != "" {
		return devicekey.DecodeSoftware([]byte(h))
	}
	k, err := devicekey.NewSoftware()
	if err != nil {
		return devicekey.Software{}, err
	}
	return k, e.setSecret(SecUploadKey, string(devicekey.EncodeSoftware(k)), "QuickLaunch")
}

// DeviceInfo describes the upload device.
type DeviceInfo struct {
	Kind        string `json:"kind"`
	Fingerprint string `json:"fingerprint"`
	PublicKey   string `json:"publicKey"`
	Registered  *bool  `json:"registered,omitempty"`
	StoreID     int64  `json:"storeId,omitempty"`
}

func (e *Engine) UploadDeviceInfo(ctx context.Context) (*DeviceInfo, error) {
	k, err := e.UploadDevice()
	if err != nil {
		return nil, err
	}
	in := &DeviceInfo{Kind: k.Kind(), Fingerprint: devicekey.Fingerprint(k.Kind(), k.PublicKey()), PublicKey: hex.EncodeToString(k.PublicKey())}
	if sc, err := e.SessionClient(); err == nil {
		var r struct {
			Devices []struct {
				ID          int64  `json:"id"`
				Fingerprint string `json:"fingerprint"`
				RevokedMs   int64  `json:"revokedMs"`
			} `json:"devices"`
		}
		if sc.Do(ctx, "GET", "/v1/dev/devices", nil, &r) == nil {
			reg := false
			for _, d := range r.Devices {
				if d.Fingerprint == in.Fingerprint && d.RevokedMs == 0 {
					reg, in.StoreID = true, d.ID
				}
			}
			in.Registered = &reg
		}
	}
	return in, nil
}

// RegisterDevice adds this computer's upload key to the team (needs a session and a fresh 2FA code).
func (e *Engine) RegisterDevice(ctx context.Context, name, code string) (*DeviceInfo, error) {
	if strings.TrimSpace(name) == "" {
		name = "QuickLaunch on " + hostname()
	}
	k, err := e.UploadDevice()
	if err != nil {
		return nil, err
	}
	sc, err := e.SessionClient()
	if err != nil {
		return nil, errors.New("registering a device needs a signed-in session: run `quicklaunch login --email …` first")
	}
	if code == "" {
		return nil, errors.New("registering a device needs a fresh two-factor code")
	}
	if err := sc.StepUp(ctx, code); err != nil {
		return nil, err
	}
	var d struct {
		ID int64 `json:"id"`
	}
	if err := sc.Do(ctx, "POST", "/v1/dev/devices", map[string]string{"name": name, "kind": k.Kind(), "publicKey": hex.EncodeToString(k.PublicKey())}, &d); err != nil {
		return nil, err
	}
	reg := true
	return &DeviceInfo{Kind: k.Kind(), Fingerprint: devicekey.Fingerprint(k.Kind(), k.PublicKey()), PublicKey: hex.EncodeToString(k.PublicKey()), Registered: &reg, StoreID: d.ID}, nil
}

func deviceHint(err error) error {
	var se *storeapi.Error
	msg := err.Error()
	if errors.As(err, &se) && (se.Code == "device_required" || se.Code == "bad_device_signature") || strings.Contains(msg, "device_required") || strings.Contains(msg, "bad_device_signature") {
		return fmt.Errorf("%w\nthis computer is not a registered upload device of your team: run `quicklaunch device register` (needs a session sign-in and a two-factor code)", err)
	}
	return err
}
