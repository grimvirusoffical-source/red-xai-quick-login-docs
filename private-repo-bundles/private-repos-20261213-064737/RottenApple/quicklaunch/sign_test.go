package quicklaunch

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func newKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

const goodManifest = `{"format":1,"appId":"com.acme.x","name":"X"}`

func TestSignAndVerifyManifest(t *testing.T) {
	pub, priv := newKey(t)
	sig, err := SignManifest([]byte(goodManifest), priv)
	if err != nil {
		t.Fatal(err)
	}
	if sig.KeyID != KeyID(pub) || sig.Pub != hex.EncodeToString(pub) {
		t.Fatalf("%+v", sig)
	}
	// round trip through the file format
	back, err := ParseManifestSig(sig.Encode())
	if err != nil {
		t.Fatal(err)
	}
	v, err := VerifyManifestSig([]byte(goodManifest), back, pub)
	if err != nil || !v.Trusted || v.KeyID != KeyID(pub) {
		t.Fatalf("%+v %v", v, err)
	}
	// without a trusted key: valid, but explicitly not trusted
	v, err = VerifyManifestSig([]byte(goodManifest), back, nil)
	if err != nil || v.Trusted {
		t.Fatalf("%+v %v", v, err)
	}
	// the private key is nowhere in the signature file
	if bytes.Contains(sig.Encode(), []byte(hex.EncodeToString(priv))) || bytes.Contains(sig.Encode(), []byte(hex.EncodeToString(priv.Seed()))) {
		t.Fatal("private key leaked into the signature file")
	}
}

func TestVerifyRejectsTampering(t *testing.T) {
	pub, priv := newKey(t)
	otherPub, _ := newKey(t)
	sig, _ := SignManifest([]byte(goodManifest), priv)
	if _, err := VerifyManifestSig([]byte(`{"format":1,"appId":"com.acme.y","name":"X"}`), sig, pub); err == nil {
		t.Fatal("changed manifest verified")
	}
	if _, err := VerifyManifestSig([]byte(goodManifest), sig, otherPub); err == nil || !strings.Contains(err.Error(), "different key") {
		t.Fatalf("wrong trusted key: %v", err)
	}
	// swap in another key's public half: the signature no longer verifies
	forged := *sig
	forged.Pub = hex.EncodeToString(otherPub)
	if _, err := VerifyManifestSig([]byte(goodManifest), &forged, nil); err == nil {
		t.Fatal("forged public key verified")
	}
	// flipped signature bit
	bad := *sig
	raw, _ := hex.DecodeString(bad.Sig)
	raw[0] ^= 1
	bad.Sig = hex.EncodeToString(raw)
	if _, err := VerifyManifestSig([]byte(goodManifest), &bad, pub); err == nil {
		t.Fatal("flipped bit verified")
	}
	for _, mut := range []func(*ManifestSig){
		func(s *ManifestSig) { s.Sig = "zz" }, func(s *ManifestSig) { s.Pub = "00" }, func(s *ManifestSig) { s.SHA256 = strings.Repeat("0", 64) },
	} {
		c := *sig
		mut(&c)
		if _, err := VerifyManifestSig([]byte(goodManifest), &c, nil); err == nil {
			t.Fatal("malformed signature verified")
		}
	}
}

func TestSignatureIsDomainSeparatedFromPackageSignatures(t *testing.T) {
	// a signature over SHA256(manifest) without our domain prefix must not verify
	pub, priv := newKey(t)
	sig, _ := SignManifest([]byte(goodManifest), priv)
	raw := ed25519.Sign(priv, mustHex(t, sig.SHA256))
	forged := *sig
	forged.Sig = hex.EncodeToString(raw)
	if _, err := VerifyManifestSig([]byte(goodManifest), &forged, pub); err == nil {
		t.Fatal("a signature without the domain prefix verified")
	}
	// and one made with the rarxai domain string does not either
	raw = ed25519.Sign(priv, append([]byte("RARXAI-SIG-v1\x00"), mustHex(t, sig.SHA256)...))
	forged.Sig = hex.EncodeToString(raw)
	if _, err := VerifyManifestSig([]byte(goodManifest), &forged, pub); err == nil {
		t.Fatal("a package-domain signature verified as a manifest signature")
	}
}

func mustHex(t *testing.T, s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSignManifestRefusesBadInput(t *testing.T) {
	_, priv := newKey(t)
	for _, in := range []string{"", "not json", "[1,2]", `"str"`, strings.Repeat(" ", MaxManifestFile+1)} {
		if _, err := SignManifest([]byte(in), priv); err == nil {
			t.Errorf("signed %.20q", in)
		}
	}
	if _, err := SignManifest([]byte(goodManifest), ed25519.PrivateKey("short")); err == nil {
		t.Fatal("short key")
	}
}

func TestParseManifestSigRefusesJunk(t *testing.T) {
	for _, in := range []string{"", "{", `{"v":2,"alg":"ed25519"}`, `{"v":1,"alg":"rsa"}`, strings.Repeat("a", 5000)} {
		if _, err := ParseManifestSig([]byte(in)); err == nil {
			t.Errorf("parsed %.20q", in)
		}
	}
}

func TestKeyFileLoadingNeverLeaksTheKey(t *testing.T) {
	_, priv := newKey(t)
	dir := t.TempDir()
	good := filepath.Join(dir, "dev.key")
	os.WriteFile(good, []byte(hex.EncodeToString(priv)+"\n"), 0o600)
	k, err := LoadSigningKeyFile(good)
	if err != nil || !bytes.Equal(k, priv) {
		t.Fatalf("%v", err)
	}
	// corrupt: right length and hex but the public half does not match the seed
	other, _ := newKey(t)
	bad := append(append([]byte{}, priv[:32]...), other...)
	badPath := filepath.Join(dir, "bad.key")
	os.WriteFile(badPath, []byte(hex.EncodeToString(bad)), 0o600)
	if _, err := LoadSigningKeyFile(badPath); err == nil || strings.Contains(err.Error(), hex.EncodeToString(bad[:8])) {
		t.Fatalf("%v", err)
	}
	// junk content: the error must not echo it
	junk := filepath.Join(dir, "junk.key")
	os.WriteFile(junk, []byte("TOPSECRETJUNK"), 0o600)
	if _, err := LoadSigningKeyFile(junk); err == nil || strings.Contains(err.Error(), "TOPSECRETJUNK") {
		t.Fatalf("%v", err)
	}
	if _, err := LoadSigningKeyFile(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("missing file")
	}
	if _, err := LoadSigningKeyFile(dir); err == nil {
		t.Fatal("a directory")
	}
	if runtime.GOOS != "windows" {
		os.Chmod(good, 0o644)
		if _, err := LoadSigningKeyFile(good); err == nil || !strings.Contains(err.Error(), "chmod 600") {
			t.Fatalf("world-readable key accepted: %v", err)
		}
	}
}
