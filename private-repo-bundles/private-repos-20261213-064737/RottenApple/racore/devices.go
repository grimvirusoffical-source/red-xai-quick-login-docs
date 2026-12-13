package racore

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"rottenapple/devicekey"
	"rottenapple/rarxai"
)

// Registered devices (SPEC §7.5, R18): "a Mac must be registered to upload; admins and the owner are exempt".
//
// A team editor registers a device's PUBLIC key from a signed-in session with a fresh 2FA step (never with
// an API key: the device is the second thing a stolen key would need). An upload then starts with a
// one-time challenge (POST /v1/uploads/challenge, 5 minutes, single use) that the device key signs together
// with the team, the device fingerprint and the file's size and sha256 (devicekey.UploadMessage). Without a
// valid device signature POST /v1/uploads answers 403 device_required. An API key whose holder is an admin
// or the owner is exempt (CapUploadNoMac). Config.AllowUploadWithoutDevice turns the rule off (tests, local
// development); production never sets it.
//
// Keys: software Ed25519 (the file keystore on Linux, Keychain on macOS), or Secure Enclave P-256. The server
// verifies both; the macOS Secure Enclave signer itself is a labelled stub (devicekey.NewSecureEnclave).

const (
	maxDevicesPerTeam = 20
	challengeTTL      = 300 // seconds
)

// DevDevice is a registered developer device.
type DevDevice struct {
	ID      int64  `rx:",id" json:"id"`
	Team    int64  `rx:"Team" json:"team"`
	Account int64  `rx:"Account" json:"account"` // who registered it
	Name    string `rx:"Name" json:"name"`
	Kind    string `rx:"Kind" json:"kind"`
	// Platform is the signing-device platform: macos (Mac and iOS builds) or windows (Windows and Android
	// builds); rarxai.DeviceTargets. Devices registered before the dev hub have "" and count as macos.
	Platform    string `rx:"Platform" json:"platform"`
	PublicKey   string `rx:"PublicKey" json:"publicKey"` // hex
	Fingerprint string `rx:"Fingerprint" json:"fingerprint"`
	CreatedMs   int64  `rx:"CreatedMs" json:"createdMs"`
	RevokedMs   int64  `rx:"RevokedMs" json:"revokedMs"`
	LastUsedMs  int64  `rx:"LastUsedMs" json:"lastUsedMs"`
}

// UploadChallenge is a one-time nonce for one team.
type UploadChallenge struct {
	ID    int64  `rx:",id"`
	Nonce string `rx:"Nonce"`
	Team  int64  `rx:"Team"`
	ExpMs int64  `rx:"ExpMs"`
	Used  bool   `rx:"Used"`
	// Purpose is "" for an upload challenge, or a dev-hub purpose (devhub.go): a challenge only works for
	// the purpose it was made for.
	Purpose string `rx:"Purpose"`
	// Key is the API key that asked for the challenge; only that key can use it (QA B8).
	Key int64 `rx:"Key"`
}

// DeviceProof is the device part of POST /v1/uploads.
type DeviceProof struct {
	Fingerprint string `json:"fingerprint"`
	Nonce       string `json:"nonce"`
	Signature   string `json:"signature"` // base64 (std)
}

// RegisterDevice records a device public key for the actor's team. The direct form (no pairing code) is
// the older `ql device init` flow for Macs; RottenCore pairs with a code instead (devhub.go).
func (s *Service) RegisterDevice(ctx context.Context, actor *Account, sess *Session, name, kind, pubHex string) (*DevDevice, error) {
	return s.RegisterDeviceOn(ctx, actor, sess, name, kind, pubHex, rarxai.DeviceMac)
}

// RegisterDeviceOn is RegisterDevice for a given signing-device platform (macos or windows).
func (s *Service) RegisterDeviceOn(ctx context.Context, actor *Account, sess *Session, name, kind, pubHex, platform string) (*DevDevice, error) {
	if err := s.RequireFresh2FA(sess); err != nil {
		return nil, err
	}
	name, pub, err := parseDeviceInput(name, kind, pubHex, platform)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	team, err := s.editorTeamLocked(ctx, actor)
	if err != nil {
		return nil, err
	}
	return s.registerDeviceLocked(ctx, actor, team, name, kind, pub, platform, "device.register")
}

func parseDeviceInput(name, kind, pubHex, platform string) (string, []byte, error) {
	name, ok := cleanText(name, 60)
	if !ok || name == "" {
		return "", nil, aerr(400, "bad_name", "give the device a name (1 to 60 characters)")
	}
	if !rarxai.ValidDevicePlatform(platform) {
		return "", nil, aerr(400, "bad_platform", "platform must be macos (a Mac: builds and signs Mac and iOS apps) or windows (a Windows PC: builds and signs Windows and Android apps)")
	}
	pub, err := hex.DecodeString(strings.TrimSpace(pubHex))
	if err != nil {
		return "", nil, aerr(400, "bad_public_key", "the public key must be hex")
	}
	if err := devicekey.ParsePublic(kind, pub); err != nil {
		return "", nil, aerr(400, "bad_public_key", "%s", err.Error())
	}
	return name, pub, nil
}

// registerDeviceLocked stores a validated device for team. Callers hold s.mu.
func (s *Service) registerDeviceLocked(ctx context.Context, actor *Account, team *Team, name, kind string, pub []byte, platform, auditKind string) (*DevDevice, error) {
	fp := devicekey.Fingerprint(kind, pub)
	all, err := s.devicesLocked(ctx, team.ID)
	if err != nil {
		return nil, err
	}
	active := 0
	for _, d := range all {
		if d.RevokedMs == 0 {
			active++
			if d.Fingerprint == fp {
				return nil, aerr(409, "device_exists", "this device is already registered")
			}
		}
	}
	if active >= maxDevicesPerTeam {
		return nil, aerr(409, "too_many_devices", "a team can register at most %d devices; remove one first", maxDevicesPerTeam)
	}
	id, err := s.nextID(ctx, fStore, "device")
	if err != nil {
		return nil, err
	}
	d := &DevDevice{ID: id, Team: team.ID, Account: actor.ID, Name: name, Kind: kind, Platform: platform, PublicKey: hex.EncodeToString(pub), Fingerprint: fp, CreatedMs: s.nowMs()}
	if err := s.put(ctx, fStore, "Device", id, d, nil); err != nil {
		return nil, err
	}
	if err := s.audit(ctx, actor.ID, auditKind, fmt.Sprintf("team:%d", team.ID), 0, fp+" "+kind+" "+platform); err != nil {
		return nil, err
	}
	return d, nil
}

func (s *Service) devicesLocked(ctx context.Context, team int64) ([]DevDevice, error) {
	recs, err := s.st.List(ctx, fStore, "Device")
	if err != nil {
		return nil, err
	}
	var out []DevDevice
	for _, r := range recs {
		var d DevDevice
		if err := DecodeRecord(r.ID, r.Body, &d); err != nil {
			return nil, err
		}
		if d.Team == team {
			if d.Platform == "" {
				d.Platform = rarxai.DeviceMac // registered before the dev hub: the Mac-only flow
			}
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Devices lists the actor's team devices.
func (s *Service) Devices(ctx context.Context, actor *Account) ([]DevDevice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.teamOfLocked(ctx, actor.ID)
	if err != nil || t == nil {
		return []DevDevice{}, err
	}
	l, err := s.devicesLocked(ctx, t.ID)
	if l == nil {
		l = []DevDevice{}
	}
	return l, err
}

// RevokeDevice removes a device (fresh 2FA). It can no longer start uploads, and every developer
// certificate issued for it is revoked through the store's revocation list (GET /v1/status).
func (s *Service) RevokeDevice(ctx context.Context, actor *Account, sess *Session, id int64) error {
	if err := s.RequireFresh2FA(sess); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	team, err := s.editorTeamLocked(ctx, actor)
	if err != nil {
		return err
	}
	var d DevDevice
	ok, err := s.get(ctx, fStore, "Device", id, &d)
	if err != nil {
		return err
	}
	if !ok || d.Team != team.ID {
		return errNotFound
	}
	if d.RevokedMs == 0 {
		d.RevokedMs = s.nowMs()
		if err := s.put(ctx, fStore, "Device", id, &d, nil); err != nil {
			return err
		}
		if err := s.audit(ctx, actor.ID, "device.revoke", fmt.Sprintf("team:%d", team.ID), 0, d.Fingerprint); err != nil {
			return err
		}
	}
	return s.revokeDeviceCertsLocked(ctx, actor, &d)
}

// NewUploadChallenge issues a one-time nonce for the key's team.
func (s *Service) NewUploadChallenge(ctx context.Context, a *KeyAuth) (string, int64, error) {
	n, err := RandBase62(32)
	if err != nil {
		return "", 0, err
	}
	exp := s.nowMs() + challengeTTL*1000
	c := &UploadChallenge{ID: hid("upload-challenge:" + n), Nonce: n, Team: a.Team.ID, ExpMs: exp, Key: authKeyID(a)}
	if err := s.put(ctx, fSessions, "UploadChallenge", c.ID, c, &TTL{Seconds: challengeTTL}); err != nil {
		return "", 0, err
	}
	return n, exp, nil
}

func uploadDeviceExempt(a *KeyAuth) bool { return a.Account != nil && a.Account.Can(CapUploadNoMac) }

// checkDeviceProof verifies (and uses up) the challenge and the device signature for an upload.
func (s *Service) checkDeviceProof(ctx context.Context, a *KeyAuth, size int64, sha string, p *DeviceProof) (int64, error) {
	if p == nil || p.Nonce == "" || p.Fingerprint == "" || p.Signature == "" {
		if s.cfg.AllowUploadWithoutDevice || uploadDeviceExempt(a) {
			return 0, nil
		}
		return 0, aerr(403, "device_required", "uploads must be signed by a registered device: register this Mac (ql device init, then add it on the Dev page) and upload again")
	}
	sig, err := base64.StdEncoding.DecodeString(p.Signature)
	if err != nil {
		return 0, aerr(403, "bad_device_signature", "the device signature is not valid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var c UploadChallenge
	ok, err := s.get(ctx, fSessions, "UploadChallenge", hid("upload-challenge:"+p.Nonce), &c)
	if err != nil {
		return 0, err
	}
	if !ok || c.Nonce != p.Nonce || c.Team != a.Team.ID || c.Key != authKeyID(a) || c.Used || s.nowMs() > c.ExpMs || c.Purpose != "" {
		return 0, aerr(403, "bad_challenge", "the upload challenge is unknown, used or expired; ask for a new one")
	}
	c.Used = true // used even if the signature is wrong: one guess per challenge
	if err := s.put(ctx, fSessions, "UploadChallenge", c.ID, &c, &TTL{Seconds: challengeTTL}); err != nil {
		return 0, err
	}
	all, err := s.devicesLocked(ctx, a.Team.ID)
	if err != nil {
		return 0, err
	}
	for i := range all {
		d := &all[i]
		if d.Fingerprint != p.Fingerprint || d.RevokedMs != 0 {
			continue
		}
		pub, _ := hex.DecodeString(d.PublicKey)
		if !devicekey.Verify(d.Kind, pub, devicekey.UploadMessage(p.Nonce, a.Team.ID, d.Fingerprint, size, sha), sig) {
			break
		}
		if !keyMayUseDevice(a.Key, d) {
			return 0, aerr(403, "device_not_yours", "this is an individual key: it only works with devices its holder registered")
		}
		d.LastUsedMs = s.nowMs()
		if err := s.put(ctx, fStore, "Device", d.ID, d, nil); err != nil {
			return 0, err
		}
		return d.ID, nil
	}
	return 0, aerr(403, "bad_device_signature", "the upload is not signed by a registered device of this team")
}

func (s *Service) deviceRoutes(ses func(string, bool, apiHandler), key func(string, apiHandler)) {
	ses("GET /v1/dev/devices", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		l, err := s.Devices(r.Context(), a)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"devices": l})
		return nil
	})
	ses("POST /v1/dev/devices", true, func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Name      string `json:"name"`
			Kind      string `json:"kind"`
			PublicKey string `json:"publicKey"`
			Platform  string `json:"platform"` // macos (default) | windows
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		if in.Platform == "" {
			in.Platform = rarxai.DeviceMac
		}
		sess, a := sessOf(r)
		d, err := s.RegisterDeviceOn(r.Context(), a, sess, in.Name, in.Kind, in.PublicKey, in.Platform)
		if err != nil {
			return err
		}
		writeJSON(w, 201, d)
		return nil
	})
	ses("DELETE /v1/dev/devices/{id}", true, func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		sess, a := sessOf(r)
		if err := s.RevokeDevice(r.Context(), a, sess, id); err != nil {
			return err
		}
		w.WriteHeader(204)
		return nil
	})
	key("POST /v1/uploads/challenge", func(w http.ResponseWriter, r *http.Request) error {
		n, exp, err := s.NewUploadChallenge(r.Context(), keyOf(r))
		if err != nil {
			return err
		}
		writeJSON(w, 201, map[string]interface{}{"nonce": n, "expiresMs": exp, "team": keyOf(r).Team.ID})
		return nil
	})
}
