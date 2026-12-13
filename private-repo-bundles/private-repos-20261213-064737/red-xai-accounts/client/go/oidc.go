package redxaccounts

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/url"
	"strings"
	"sync"
	"time"
)

var b64 = base64.RawURLEncoding

// PKCE is one verifier/challenge pair (S256).
type PKCE struct{ Verifier, Challenge string }

// NewPKCE makes a 43-character verifier and its S256 challenge.
func NewPKCE() PKCE {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	v := b64.EncodeToString(b)
	sum := sha256.Sum256([]byte(v))
	return PKCE{Verifier: v, Challenge: b64.EncodeToString(sum[:])}
}

// RandomState returns a random state/nonce value.
func RandomState() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return b64.EncodeToString(b)
}

// AuthorizeURL builds the /oauth2/authorize URL. Extra pairs (e.g. "screen_hint","signup") are appended.
func (c *Client) AuthorizeURL(redirectURI, scope, state, nonce string, p PKCE, extra ...string) string {
	q := url.Values{"client_id": {c.ClientID}, "redirect_uri": {redirectURI}, "response_type": {"code"}, "scope": {scope},
		"state": {state}, "code_challenge": {p.Challenge}, "code_challenge_method": {"S256"}}
	if nonce != "" {
		q.Set("nonce", nonce)
	}
	for i := 0; i+1 < len(extra); i += 2 {
		q.Set(extra[i], extra[i+1])
	}
	return c.Issuer + "/oauth2/authorize?" + q.Encode()
}

// Tokens is the /oauth2/token answer.
type Tokens struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	IDToken      string `json:"id_token"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
}

func (c *Client) ExchangeCode(ctx context.Context, code, redirectURI, verifier string) (*Tokens, error) {
	var t Tokens
	return &t, c.form(ctx, "/oauth2/token", url.Values{"grant_type": {"authorization_code"}, "code": {code},
		"redirect_uri": {redirectURI}, "code_verifier": {verifier}}, &t)
}

// Refresh rotates a refresh token. Always store the new one: reusing an old one revokes the whole family.
func (c *Client) Refresh(ctx context.Context, refresh string) (*Tokens, error) {
	var t Tokens
	return &t, c.form(ctx, "/oauth2/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}}, &t)
}

// ExchangeSession trades a fresh rxa_s_ session (from quick sign-up/login in a first-party app) for tokens.
func (c *Client) ExchangeSession(ctx context.Context, session, scope string) (*Tokens, error) {
	var t Tokens
	return &t, c.form(ctx, "/oauth2/token", url.Values{"grant_type": {"urn:red-xai:grant-type:session"},
		"subject_token": {session}, "scope": {scope}}, &t)
}

func (c *Client) Revoke(ctx context.Context, refresh string) error {
	return c.form(ctx, "/oauth2/revoke", url.Values{"token": {refresh}}, nil)
}

// Userinfo calls /oauth2/userinfo with an access token.
func (c *Client) Userinfo(ctx context.Context, accessToken string) (map[string]any, error) {
	out := map[string]any{}
	return out, c.do(WithSession(ctx, accessToken), "GET", "/oauth2/userinfo", nil, &out)
}

// Verifier checks ES256 tokens locally against the issuer's JWKS (cached, refetched on an unknown kid).
type Verifier struct {
	c      *Client
	mu     sync.Mutex
	keys   map[string]*ecdsa.PublicKey
	last   time.Time
	Leeway time.Duration
	Now    func() time.Time
}

// NewVerifier returns a verifier with 60 s leeway.
func (c *Client) NewVerifier() *Verifier {
	return &Verifier{c: c, keys: map[string]*ecdsa.PublicKey{}, Leeway: 60 * time.Second, Now: time.Now}
}

// ErrInvalidToken is returned for any bad token.
var ErrInvalidToken = errors.New("red-xai accounts: invalid token")

func (v *Verifier) key(ctx context.Context, kid string) (*ecdsa.PublicKey, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if k := v.keys[kid]; k != nil {
		return k, nil
	}
	if time.Since(v.last) < 10*time.Second {
		return nil, ErrInvalidToken
	}
	var jwks struct {
		Keys []struct{ Kid, Kty, Crv, X, Y string }
	}
	if err := v.c.do(ctx, "GET", "/oauth2/jwks", nil, &jwks); err != nil {
		return nil, err
	}
	v.last = time.Now()
	for _, k := range jwks.Keys {
		if k.Kty != "EC" || k.Crv != "P-256" {
			continue
		}
		x, err1 := b64.DecodeString(k.X)
		y, err2 := b64.DecodeString(k.Y)
		if err1 != nil || err2 != nil {
			continue
		}
		v.keys[k.Kid] = &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
	}
	if k := v.keys[kid]; k != nil {
		return k, nil
	}
	return nil, ErrInvalidToken
}

// VerifyAccess checks an access token (typ at+jwt) for iss, aud = the client id, exp/nbf/iat, and returns claims.
func (v *Verifier) VerifyAccess(ctx context.Context, tok string) (map[string]any, error) {
	return v.verify(ctx, tok, "at+jwt")
}

// VerifyID checks an ID token the same way (typ JWT).
func (v *Verifier) VerifyID(ctx context.Context, tok string) (map[string]any, error) {
	return v.verify(ctx, tok, "JWT")
}

func (v *Verifier) verify(ctx context.Context, tok, typ string) (map[string]any, error) {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return nil, ErrInvalidToken
	}
	var h struct{ Alg, Kid, Typ string }
	hb, err := b64.DecodeString(parts[0])
	if err != nil || json.Unmarshal(hb, &h) != nil || h.Alg != "ES256" || h.Typ != typ {
		return nil, ErrInvalidToken
	}
	k, err := v.key(ctx, h.Kid)
	if err != nil {
		return nil, ErrInvalidToken
	}
	sig, err := b64.DecodeString(parts[2])
	if err != nil || len(sig) != 64 {
		return nil, ErrInvalidToken
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(k, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		return nil, ErrInvalidToken
	}
	pb, err := b64.DecodeString(parts[1])
	c := map[string]any{}
	if err != nil || json.Unmarshal(pb, &c) != nil {
		return nil, ErrInvalidToken
	}
	now := v.Now()
	num := func(n string) (time.Time, bool) {
		f, ok := c[n].(float64)
		return time.Unix(int64(f), 0), ok
	}
	if c["iss"] != v.c.Issuer || c["aud"] != v.c.ClientID {
		return nil, ErrInvalidToken
	}
	if exp, ok := num("exp"); !ok || now.After(exp.Add(v.Leeway)) {
		return nil, ErrInvalidToken
	}
	if nbf, ok := num("nbf"); ok && now.Add(v.Leeway).Before(nbf) {
		return nil, ErrInvalidToken
	}
	if iat, ok := num("iat"); ok && now.Add(v.Leeway).Before(iat) {
		return nil, ErrInvalidToken
	}
	return c, nil
}

// AMR returns the amr claim (RFC 8176: "pwd", plus "otp" or "sms").
func AMR(claims map[string]any) []string {
	var out []string
	if l, ok := claims["amr"].([]any); ok {
		for _, x := range l {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}
