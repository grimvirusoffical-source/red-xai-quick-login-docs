package accounts

import (
	"context"

	"github.com/grimvirusoffical-source/red-xai-accounts/internal/crypto"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/store"
)

// TosRead records that the person scrolled to the bottom and clicked "Read ToS". It returns the grant token.
// appVersion is the version of the app's own terms shown with the central terms ("" when the app has none).
func (s *Service) TosRead(ctx context.Context, app, version string, appVersion ...string) (string, error) {
	a, err := s.App(ctx, app)
	if err != nil {
		return "", err
	}
	av := ""
	if len(appVersion) > 0 {
		av = appVersion[0]
	}
	if a.TosVersion != "" && av == "" {
		return "", ferr(400, "appVersion", "tos_app_version_required", "This app has its own Terms: send appVersion (from GET /v1/tos?app=) with Read ToS.")
	}
	if version != s.cfg.Terms.Version || (a.TosVersion != "" && av != a.TosVersion) {
		return "", aerr(409, "tos_changed", "The Terms of Service changed. Read the current version.")
	}
	tok := crypto.Token("rxa_t_")
	now := s.nowMs()
	g := tosGrant{Stage: "read", Version: version, AppVersion: a.TosVersion, App: app, CreatedMs: now, ReadMs: now, ExpiresMs: now + TosGrantLifetime.Milliseconds()}
	return tok, store.PutAs(ctx, s.st, kindTosGrant, crypto.HashToken(tok), &g)
}

func (s *Service) loadGrant(ctx context.Context, tok string) (*tosGrant, error) {
	var g tosGrant
	ok, err := store.GetAs(ctx, s.st, kindTosGrant, crypto.HashToken(tok), &g)
	if err != nil {
		return nil, err
	}
	if !ok || g.Used || s.nowMs() > g.ExpiresMs {
		return nil, ferr(400, "tosGrant", "tos_grant_invalid", "Your Terms of Service confirmation expired. Read and agree to the Terms again.")
	}
	return &g, nil
}

// TosAgree advances a read grant to agreed ("Agree to ToS"). Agree without Read is refused.
func (s *Service) TosAgree(ctx context.Context, tok string) error {
	if tok == "" {
		return ferr(400, "tosGrant", "tos_not_read", "Read the Terms of Service first: scroll to the bottom and click Read ToS.")
	}
	g, err := s.loadGrant(ctx, tok)
	if err != nil {
		return err
	}
	if g.Version != s.cfg.Terms.Version {
		return aerr(409, "tos_changed", "The Terms of Service changed. Read the current version.")
	}
	if g.Stage != "read" && g.Stage != "agreed" {
		return ferr(409, "tosGrant", "tos_not_read", "Read the Terms of Service first.")
	}
	g.Stage, g.AgreedMs = "agreed", s.nowMs()
	return store.PutAs(ctx, s.st, kindTosGrant, crypto.HashToken(tok), g)
}

// checkGrant verifies an agreed grant for app without consuming it.
func (s *Service) checkGrant(ctx context.Context, tok, app string) error {
	if tok == "" {
		return ferr(400, "tosGrant", "tos_required", "You need to read and agree to the Terms of Service to create a Red-XAI Account.")
	}
	g, err := s.loadGrant(ctx, tok)
	if err != nil {
		return err
	}
	if g.Version != s.cfg.Terms.Version {
		return aerr(409, "tos_changed", "The Terms of Service changed while you were signing up. Read and agree to the current version.")
	}
	if g.Stage != "agreed" {
		return ferr(400, "tosGrant", "tos_not_read", "Click Agree to ToS after reading the Terms.")
	}
	if g.App != app {
		return ferr(400, "tosGrant", "tos_grant_invalid", "That Terms confirmation belongs to another app.")
	}
	if a, err := s.App(ctx, app); err == nil && a.TosVersion != g.AppVersion {
		return aerr(409, "tos_changed", "This app's terms changed while you were signing up. Read and agree to the current version.")
	}
	return nil
}

func (s *Service) consumeGrant(ctx context.Context, tok string) error {
	g, err := s.loadGrant(ctx, tok)
	if err != nil {
		return err
	}
	g.Used = true
	return store.PutAs(ctx, s.st, kindTosGrant, crypto.HashToken(tok), g)
}

func (s *Service) recordAcceptance(ctx context.Context, a *Account, app, ip string) error {
	now := s.nowMs()
	a.TosVersion, a.TosAcceptedMs, a.TosApp = s.cfg.Terms.Version, now, app
	av := ""
	if ap, err := s.App(ctx, app); err == nil && ap.TosVersion != "" {
		av = ap.TosVersion
		a.setAppTos(app, av)
	}
	r := TosAcceptance{Account: a.ID, Version: s.cfg.Terms.Version, AppVersion: av, App: app, AcceptedMs: now, IPHash: s.cfg.DataKey.IPHash(ip)}
	return store.PutAs(ctx, s.st, kindTosAccept, crypto.ID("tos_"), &r)
}

// AcceptTos re-accepts the current terms from a session (pending "tos").
func (s *Service) AcceptTos(ctx context.Context, sess *Session, grant, ip string) error {
	if err := s.checkGrant(ctx, grant, sess.App); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadAccount(ctx, sess.Account)
	if err != nil {
		return err
	}
	if err := s.consumeGrant(ctx, grant); err != nil {
		return err
	}
	if err := s.recordAcceptance(ctx, a, sess.App, ip); err != nil {
		return err
	}
	if err := s.saveAccount(ctx, a); err != nil {
		return err
	}
	s.audit(ctx, a.ID, "tos.accepted", a.ID, sess.App, ip, s.cfg.Terms.Version)
	return s.clearPending(ctx, sess, PendingTos)
}

// TosHistory lists an account's acceptances.
func (s *Service) TosHistory(ctx context.Context, account string) ([]TosAcceptance, error) {
	recs, err := s.st.List(ctx, kindTosAccept)
	if err != nil {
		return nil, err
	}
	var out []TosAcceptance
	for _, r := range recs {
		var t TosAcceptance
		if store.FromMap(r, &t) == nil && t.Account == account {
			out = append(out, t)
		}
	}
	return out, nil
}
