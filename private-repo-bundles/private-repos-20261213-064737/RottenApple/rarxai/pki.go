package rarxai

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Certificate kinds.
const (
	KindCA        = "ca"
	KindDeveloper = "developer"
)

// Subject identifies the certificate holder.
type Subject struct {
	Name   string `json:"name"`
	TeamID string `json:"teamId"`
	DevID  string `json:"devId"`
}

// Cert is a small purpose-built certificate (JSON, Ed25519). It is NOT X.509 (SPEC §7.4 describes
// X.509; this is the P1 stand-in used by the test PKI and by the launcher's future verifier).
//
// Test certificates carry Test=true. A verifier in Production mode refuses them, and a production
// trust set never contains a test root, so a test key cannot validate in production.
type Cert struct {
	Version   int     `json:"version"`
	Serial    string  `json:"serial"`
	Kind      string  `json:"kind"`
	Subject   Subject `json:"subject"`
	PublicKey []byte  `json:"publicKey"`
	NotBefore int64   `json:"notBefore"` // unix seconds
	NotAfter  int64   `json:"notAfter"`
	Test      bool    `json:"test"`
	// Platforms and Device bind a developer certificate to the registered signing device it was issued
	// for (dev hub, docs/DEV_HUB_API.md): Platforms are the target OSes that device may sign (see
	// DeviceTargets) and Device is its fingerprint. Both are omitted when empty, so certificates issued
	// before the dev hub keep their exact signed bytes; such a certificate carries no platform limit.
	Platforms []string `json:"platforms,omitempty"`
	Device    string   `json:"device,omitempty"`
	Issuer    string   `json:"issuer"` // KeyFingerprint of the issuing public key
	Signature []byte   `json:"signature"`
}

// KeyFingerprint is "sha256:" + hex(SHA-256(public key)).
func KeyFingerprint(pub ed25519.PublicKey) string {
	s := sha256.Sum256(pub)
	return "sha256:" + hex.EncodeToString(s[:])
}

func (c *Cert) tbs() ([]byte, error) {
	t := *c
	t.Signature = nil
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(&t); err != nil {
		return nil, err
	}
	return append([]byte("RARXAI-CERT-v1\x00"), bytes.TrimRight(buf.Bytes(), "\n")...), nil
}

// Fingerprint identifies the certificate (hash of its full canonical JSON, signature included).
func (c *Cert) Fingerprint() string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(c)
	s := sha256.Sum256(bytes.TrimRight(buf.Bytes(), "\n"))
	return "sha256:" + hex.EncodeToString(s[:])
}

// Sign signs c with the issuer key and sets Issuer and Signature.
func (c *Cert) Sign(issuer ed25519.PrivateKey) error {
	if len(c.PublicKey) != ed25519.PublicKeySize {
		return errors.New("certificate has no public key")
	}
	c.Version = 1
	c.Issuer = KeyFingerprint(issuer.Public().(ed25519.PublicKey))
	msg, err := c.tbs()
	if err != nil {
		return err
	}
	c.Signature = ed25519.Sign(issuer, msg)
	return nil
}

func (c *Cert) verifySig(issuer ed25519.PublicKey) error {
	if len(c.Signature) != ed25519.SignatureSize || len(issuer) != ed25519.PublicKeySize {
		return errors.New("bad signature or key size")
	}
	if KeyFingerprint(issuer) != c.Issuer {
		return errors.New("issuer fingerprint does not match the signing key")
	}
	msg, err := c.tbs()
	if err != nil {
		return err
	}
	if !ed25519.Verify(issuer, msg, c.Signature) {
		return errors.New("signature does not verify")
	}
	return nil
}

// TrustRoot is a pinned root public key.
type TrustRoot struct {
	Name      string
	PublicKey ed25519.PublicKey
	Test      bool // a test root; refused in Production mode
}

// ChainPolicy configures chain verification.
type ChainPolicy struct {
	Roots      []TrustRoot
	Production bool                 // refuse every Test cert and Test root
	Now        time.Time            // zero = time.Now()
	Revoked    func(fp string) bool // optional revocation list lookup by cert fingerprint
}

// ErrChain wraps certificate chain failures.
var ErrChain = errors.New("certificate chain rejected")

func cErr(format string, a ...interface{}) error {
	return fmt.Errorf("%w: %s", ErrChain, fmt.Sprintf(format, a...))
}

// VerifyChain checks chain[0] (leaf, KindDeveloper) up to a pinned root. Intermediate certificates
// must be KindCA. At most 3 certificates.
func VerifyChain(chain []Cert, pol ChainPolicy) (*Cert, error) {
	if len(chain) == 0 || len(chain) > 3 {
		return nil, cErr("chain must have 1 to 3 certificates")
	}
	now := pol.Now
	if now.IsZero() {
		now = time.Now()
	}
	for i := range chain {
		c := &chain[i]
		if c.Version != 1 {
			return nil, cErr("certificate %d: unsupported version %d", i, c.Version)
		}
		if len(c.PublicKey) != ed25519.PublicKeySize {
			return nil, cErr("certificate %d: bad public key", i)
		}
		wantKind := KindCA
		if i == 0 {
			wantKind = KindDeveloper
		}
		if c.Kind != wantKind {
			return nil, cErr("certificate %d: kind %q, expected %q", i, c.Kind, wantKind)
		}
		if pol.Production && c.Test {
			return nil, cErr("certificate %d is a test certificate; not valid in production", i)
		}
		if t := now.Unix(); t < c.NotBefore || t > c.NotAfter {
			return nil, cErr("certificate %d is not valid at this time", i)
		}
		if pol.Revoked != nil && pol.Revoked(c.Fingerprint()) {
			return nil, cErr("certificate %d is revoked", i)
		}
	}
	for i := 0; i < len(chain)-1; i++ {
		if err := chain[i].verifySig(ed25519.PublicKey(chain[i+1].PublicKey)); err != nil {
			return nil, cErr("certificate %d: %v", i, err)
		}
	}
	top := &chain[len(chain)-1]
	for _, r := range pol.Roots {
		if pol.Production && r.Test {
			continue
		}
		if top.verifySig(r.PublicKey) == nil {
			return &chain[0], nil
		}
	}
	return nil, cErr("no trusted root signed this chain")
}

// NewKeyPair creates an Ed25519 key pair from crypto/rand.
func NewKeyPair() (ed25519.PublicKey, ed25519.PrivateKey, error) {
	return ed25519.GenerateKey(nil)
}

// Signing-device platforms (Josh, 2026-10-19): a Mac builds and signs Mac and iOS apps, a Windows PC builds
// and signs Windows and Android apps. Linux and web (browser extension) targets need neither toolchain, so
// either device may sign them (specs/rottencore-poisonapple-plan.md §5.1).
const (
	DeviceMac     = "macos"
	DeviceWindows = "windows"
)

var deviceTargets = map[string][]string{
	DeviceMac:     {"ios", "linux", "macos", "web"},
	DeviceWindows: {"android", "linux", "web", "windows"},
}

// DeviceTargets returns the manifest platform OSes a device of that platform may sign (sorted), or nil
// for an unknown device platform.
func DeviceTargets(device string) []string {
	t, ok := deviceTargets[device]
	if !ok {
		return nil
	}
	return append([]string(nil), t...)
}

// ValidDevicePlatform reports whether p is a signing-device platform.
func ValidDevicePlatform(p string) bool { _, ok := deviceTargets[p]; return ok }

// DeviceFor names the device platform that signs target OS os ("" when any device may).
func DeviceFor(os string) string {
	switch os {
	case "macos", "ios":
		return DeviceMac
	case "windows", "android":
		return DeviceWindows
	}
	return ""
}

// AllowsOS reports whether the certificate may sign a build for target OS os. A certificate without
// Platforms (issued before the dev hub) has no platform limit.
func (c *Cert) AllowsOS(os string) bool {
	if len(c.Platforms) == 0 {
		return true
	}
	for _, p := range c.Platforms {
		if p == os {
			return true
		}
	}
	return false
}

// IssueDeviceCert creates and signs a developer certificate bound to a registered signing device: it
// carries the device's fingerprint and the targets its platform may sign.
func IssueDeviceCert(issuer ed25519.PrivateKey, pub ed25519.PublicKey, sub Subject, serial, devicePlatform, deviceFP string, from, to time.Time, test bool) (*Cert, error) {
	targets := DeviceTargets(devicePlatform)
	if targets == nil {
		return nil, fmt.Errorf("unknown device platform %q", devicePlatform)
	}
	if deviceFP == "" {
		return nil, errors.New("a device certificate names its device")
	}
	c := &Cert{Serial: serial, Kind: KindDeveloper, Subject: sub, PublicKey: pub, NotBefore: from.Unix(), NotAfter: to.Unix(), Test: test,
		Platforms: targets, Device: deviceFP}
	return c, c.Sign(issuer)
}

// IssueDeveloperCert creates and signs a developer certificate.
func IssueDeveloperCert(issuer ed25519.PrivateKey, pub ed25519.PublicKey, sub Subject, serial string, from, to time.Time, test bool) (*Cert, error) {
	c := &Cert{Serial: serial, Kind: KindDeveloper, Subject: sub, PublicKey: pub, NotBefore: from.Unix(), NotAfter: to.Unix(), Test: test}
	return c, c.Sign(issuer)
}
