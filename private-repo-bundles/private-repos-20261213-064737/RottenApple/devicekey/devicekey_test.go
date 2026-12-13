package devicekey

import (
	"errors"
	"testing"
)

func TestSignVerifyBothKinds(t *testing.T) {
	sw, err := NewSoftware()
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewP256ForTests()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []Signer{sw, p} {
		fp := Fingerprint(s.Kind(), s.PublicKey())
		msg := UploadMessage("nonce1", 7, fp, 100, "AB")
		sig, err := s.Sign(msg)
		if err != nil {
			t.Fatal(err)
		}
		if !Verify(s.Kind(), s.PublicKey(), msg, sig) {
			t.Fatalf("%s: does not verify", s.Kind())
		}
		for _, other := range [][]byte{UploadMessage("nonce2", 7, fp, 100, "ab"), UploadMessage("nonce1", 8, fp, 100, "ab"), UploadMessage("nonce1", 7, fp, 101, "ab")} {
			if Verify(s.Kind(), s.PublicKey(), other, sig) {
				t.Fatalf("%s: verified a different message", s.Kind())
			}
		}
		// same message regardless of hex case
		if !Verify(s.Kind(), s.PublicKey(), UploadMessage("nonce1", 7, fp, 100, "ab"), sig) {
			t.Fatal("hex case changed the message")
		}
	}
	if Verify(KindSoftware, p.PublicKey(), []byte("x"), []byte("y")) || Verify("other", sw.PublicKey(), nil, nil) {
		t.Fatal("wrong kind accepted")
	}
	back, err := DecodeSoftware(EncodeSoftware(sw))
	if err != nil || string(back.PublicKey()) != string(sw.PublicKey()) {
		t.Fatal("round trip")
	}
	if _, err := DecodeSoftware([]byte("zz")); err == nil {
		t.Fatal("junk decoded")
	}
}

func TestSecureEnclaveIsALabelledStub(t *testing.T) {
	if SecureEnclaveAvailable() {
		t.Fatal("the stub says it is available")
	}
	if _, err := NewSecureEnclave("ql"); err == nil {
		t.Fatal("stub returned a key")
	} else if errors.Is(err, ErrSecureEnclaveNotBuilt) {
		t.Log("darwin stub")
	}
}
