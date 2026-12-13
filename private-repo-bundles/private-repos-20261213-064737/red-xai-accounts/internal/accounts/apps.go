package accounts

import (
	"context"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/grimvirusoffical-source/red-xai-accounts/internal/crypto"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/rules"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/store"
)

var appIDRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,39}$`)

// RegisterApp creates or updates an OAuth client. MinAge below 13 is refused. A confidential client gets a new
// secret (returned once).
func (s *Service) RegisterApp(ctx context.Context, actor string, in App) (secret string, err error) {
	if !appIDRe.MatchString(in.ID) {
		return "", ferr(400, "id", "bad_app_id", "App ids are 2-40 lower-case letters, digits and hyphens.")
	}
	if in.MinAge == 0 {
		in.MinAge = rules.CentralMinAge
	}
	if in.MinAge < rules.CentralMinAge {
		return "", ferr(400, "minAge", "min_age_too_low", "Apps cannot set a minimum age below 13 (the Red-XAI minimum).")
	}
	if in.MinAge > rules.MaxAge {
		return "", ferr(400, "minAge", "min_age_too_high", "That minimum age is not possible.")
	}
	if strings.TrimSpace(in.Name) == "" {
		in.Name = in.ID
	}
	for _, r := range in.RedirectURIs {
		u, err := url.Parse(r)
		if err != nil || u.Fragment != "" || u.Host == "" && u.Scheme != "com.redxai.quicklaunch" && !strings.Contains(u.Scheme, ".") {
			return "", ferr(400, "redirectUris", "bad_redirect_uri", "Redirect URIs must be absolute, without a fragment.")
		}
		if u.Scheme == "http" && u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1" {
			return "", ferr(400, "redirectUris", "bad_redirect_uri", "http redirect URIs are only allowed for loopback (native apps).")
		}
	}
	var cur App
	exists, err := store.GetAs(ctx, s.st, kindApp, in.ID, &cur)
	if err != nil {
		return "", err
	}
	in.CreatedMs = s.nowMs()
	if exists {
		in.CreatedMs = cur.CreatedMs
		in.SecretHash = cur.SecretHash
	}
	if !in.Public && in.SecretHash == "" {
		secret = crypto.Token("rxa_cs_")
		in.SecretHash = crypto.HashToken(secret)
	}
	if in.Public {
		in.SecretHash = ""
	}
	if err := store.PutAs(ctx, s.st, kindApp, in.ID, &in); err != nil {
		return "", err
	}
	s.audit(ctx, actor, "app.registered", in.ID, in.ID, "", "minAge="+itoa(in.MinAge))
	return secret, nil
}

// RotateAppSecret issues a new secret for a confidential client.
func (s *Service) RotateAppSecret(ctx context.Context, actor, id string) (string, error) {
	a, err := s.App(ctx, id)
	if err != nil || a.Public {
		return "", aerr(400, "not_confidential", "Only confidential apps have secrets.")
	}
	secret := crypto.Token("rxa_cs_")
	a.SecretHash = crypto.HashToken(secret)
	if err := store.PutAs(ctx, s.st, kindApp, id, a); err != nil {
		return "", err
	}
	s.audit(ctx, actor, "app.secret_rotated", id, id, "", "")
	return secret, nil
}

// App loads a registered app.
func (s *Service) App(ctx context.Context, id string) (*App, error) {
	if id == "" {
		id = AccountsApp
	}
	var a App
	ok, err := store.GetAs(ctx, s.st, kindApp, id, &a)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ferr(400, "app", "unknown_app", "This app is not registered with Red-XAI Accounts.")
	}
	return &a, nil
}

// Apps lists every app.
func (s *Service) Apps(ctx context.Context) ([]App, error) {
	recs, err := s.st.List(ctx, kindApp)
	if err != nil {
		return nil, err
	}
	out := []App{}
	for _, r := range recs {
		var a App
		if store.FromMap(r, &a) == nil {
			a.SecretHash = ""
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// AuthenticateApp checks a confidential client's secret.
func (s *Service) AuthenticateApp(ctx context.Context, id, secret string) (*App, error) {
	a, err := s.App(ctx, id)
	if err != nil {
		return nil, aerr(401, "invalid_client", "Unknown app or wrong secret.")
	}
	if a.Public || secret == "" || !constEq(crypto.HashToken(secret), a.SecretHash) {
		return nil, aerr(401, "invalid_client", "Unknown app or wrong secret.")
	}
	return a, nil
}

func constEq(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var v byte
	for i := 0; i < len(a); i++ {
		v |= a[i] ^ b[i]
	}
	return v == 0
}

func isLoopback(h string) bool {
	return h == "127.0.0.1" || h == "[::1]" || h == "::1" || h == "localhost"
}

// RedirectAllowed matches a requested redirect_uri against the registered ones: exactly, or, for an http
// loopback URI registered without a port (desktop apps, RFC 8252 §7.3), the same scheme, host, path and query
// with any port.
func (a *App) RedirectAllowed(uri string) bool {
	for _, r := range a.RedirectURIs {
		if r == uri {
			return true
		}
	}
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "http" || !isLoopback(u.Hostname()) || u.Fragment != "" || u.User != nil {
		return false
	}
	for _, r := range a.RedirectURIs {
		ru, err := url.Parse(r)
		if err != nil || ru.Scheme != "http" || ru.Port() != "" || !isLoopback(ru.Hostname()) {
			continue
		}
		if ru.Hostname() == u.Hostname() && ru.EscapedPath() == u.EscapedPath() && ru.RawQuery == u.RawQuery {
			return true
		}
	}
	return false
}
