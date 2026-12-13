// Package oidc is the OpenID Connect / OAuth 2.0 provider: ES256 keys, JWT signing and verification, and the
// token logic used by the HTTP layer.
package oidc

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"sync"
	"time"

	"github.com/grimvirusoffical-source/red-xai-accounts/internal/crypto"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/store"
)

// JWK is a public EC key.
type JWK struct {
	Kty string `json:"kty"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	Alg string `json:"alg"`
}

type signingKey struct {
	Key        string `json:"key"`
	Alg        string `json:"alg"`
	PublicJWK  JWK    `json:"publicJwk"`
	PrivateEnc string `json:"privateEnc"`
	CreatedMs  int64  `json:"createdMs"`
	Active     bool   `json:"active"`
}

// Keys holds the signing keys (the active one signs; all are published).
type Keys struct {
	mu     sync.RWMutex
	active *ecdsa.PrivateKey
	kid    string
	pub    map[string]*ecdsa.PublicKey
	jwks   []JWK
}

var b64 = base64.RawURLEncoding

func jwkOf(pub *ecdsa.PublicKey, kid string) JWK {
	return JWK{Kty: "EC", Crv: "P-256", X: b64.EncodeToString(pad32(pub.X.Bytes())), Y: b64.EncodeToString(pad32(pub.Y.Bytes())), Kid: kid, Use: "sig", Alg: "ES256"}
}

func pad32(b []byte) []byte {
	if len(b) >= 32 {
		return b
	}
	return append(make([]byte, 32-len(b)), b...)
}

// LoadKeys reads the keys from the store and creates the first one when there is none.
func LoadKeys(ctx context.Context, st store.Store, dk *crypto.DataKey, now time.Time) (*Keys, error) {
	recs, err := st.List(ctx, "signing_key")
	if err != nil {
		return nil, err
	}
	k := &Keys{pub: map[string]*ecdsa.PublicKey{}}
	for _, r := range recs {
		var sk signingKey
		if err := store.FromMap(r, &sk); err != nil {
			return nil, err
		}
		der, err := dk.Open(sk.PrivateEnc, "signing_key:"+sk.Key)
		if err != nil {
			return nil, errors.New("oidc: a signing key does not open with this data key")
		}
		raw, _ := base64.StdEncoding.DecodeString(der)
		priv, err := x509.ParseECPrivateKey(raw)
		if err != nil {
			return nil, err
		}
		k.pub[sk.Key] = &priv.PublicKey
		k.jwks = append(k.jwks, jwkOf(&priv.PublicKey, sk.Key))
		if sk.Active {
			k.active, k.kid = priv, sk.Key
		}
	}
	if k.active == nil {
		if err := k.Rotate(ctx, st, dk, now); err != nil {
			return nil, err
		}
	}
	return k, nil
}

// Rotate creates a new active key; old keys stay published so issued tokens keep verifying.
func (k *Keys) Rotate(ctx context.Context, st store.Store, dk *crypto.DataKey, now time.Time) error {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	der, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return err
	}
	kid := crypto.ID("k")[:14]
	sk := signingKey{Alg: "ES256", PublicJWK: jwkOf(&priv.PublicKey, kid), PrivateEnc: dk.Seal(base64.StdEncoding.EncodeToString(der), "signing_key:"+kid),
		CreatedMs: now.UnixMilli(), Active: true}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.kid != "" {
		var old signingKey
		if ok, _ := store.GetAs(ctx, st, "signing_key", k.kid, &old); ok {
			old.Active = false
			_ = store.PutAs(ctx, st, "signing_key", k.kid, &old)
		}
	}
	if err := store.PutAs(ctx, st, "signing_key", kid, &sk); err != nil {
		return err
	}
	k.active, k.kid = priv, kid
	k.pub[kid] = &priv.PublicKey
	k.jwks = append(k.jwks, sk.PublicJWK)
	return nil
}

// JWKS is the public key set.
func (k *Keys) JWKS() map[string]any {
	k.mu.RLock()
	defer k.mu.RUnlock()
	return map[string]any{"keys": append([]JWK(nil), k.jwks...)}
}

// Sign makes a compact ES256 JWT.
func (k *Keys) Sign(claims map[string]any, typ string) (string, error) {
	k.mu.RLock()
	priv, kid := k.active, k.kid
	k.mu.RUnlock()
	h, _ := json.Marshal(map[string]string{"alg": "ES256", "typ": typ, "kid": kid})
	p, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	in := b64.EncodeToString(h) + "." + b64.EncodeToString(p)
	sum := sha256.Sum256([]byte(in))
	r, s, err := ecdsa.Sign(rand.Reader, priv, sum[:])
	if err != nil {
		return "", err
	}
	sig := append(pad32(r.Bytes()), pad32(s.Bytes())...)
	return in + "." + b64.EncodeToString(sig), nil
}

// ErrToken is any invalid token.
var ErrToken = errors.New("invalid token")

// Verify checks signature, typ, iss, exp and (when aud != "") aud, and returns the claims.
func (k *Keys) Verify(tok, typ, iss, aud string, now time.Time) (map[string]any, error) {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return nil, ErrToken
	}
	hb, err1 := b64.DecodeString(parts[0])
	pb, err2 := b64.DecodeString(parts[1])
	sb, err3 := b64.DecodeString(parts[2])
	if err1 != nil || err2 != nil || err3 != nil || len(sb) != 64 {
		return nil, ErrToken
	}
	var h struct{ Alg, Typ, Kid string }
	if json.Unmarshal(hb, &h) != nil || h.Alg != "ES256" || h.Typ != typ {
		return nil, ErrToken
	}
	k.mu.RLock()
	pub := k.pub[h.Kid]
	k.mu.RUnlock()
	if pub == nil {
		return nil, ErrToken
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(pub, sum[:], new(big.Int).SetBytes(sb[:32]), new(big.Int).SetBytes(sb[32:])) {
		return nil, ErrToken
	}
	var c map[string]any
	if json.Unmarshal(pb, &c) != nil {
		return nil, ErrToken
	}
	exp, _ := c["exp"].(float64)
	if c["iss"] != iss || int64(exp) <= now.Unix() {
		return nil, ErrToken
	}
	if aud != "" && c["aud"] != aud {
		return nil, ErrToken
	}
	return c, nil
}
