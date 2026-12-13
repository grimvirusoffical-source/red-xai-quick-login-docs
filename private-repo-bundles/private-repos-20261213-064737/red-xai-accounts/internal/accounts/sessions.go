package accounts

import (
	"context"
	"strings"

	"github.com/grimvirusoffical-source/red-xai-accounts/internal/crypto"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/store"
)

func (s *Service) createSession(ctx context.Context, a *Account, app, ip, ua string, amr, pending []string) (string, *Session, error) {
	policy, _ := normalizeSessionPolicy("", 0)
	return s.createSessionWithPolicy(ctx, a, app, ip, ua, amr, pending, policy)
}

func (s *Service) createSessionWithPolicy(ctx context.Context, a *Account, app, ip, ua string, amr, pending []string, policy sessionPolicy) (string, *Session, error) {
	tok := crypto.Token("rxa_s_")
	now := s.nowMs()
	if len(ua) > 200 {
		ua = ua[:200]
	}
	if pending == nil {
		pending = []string{}
	}
	expires := now + policy.Lifetime.Milliseconds()
	if policy.NoExpiry {
		expires = 0
	}
	idleMs := policy.Idle.Milliseconds()
	if policy.NoIdle {
		idleMs = -1
	}
	sess := &Session{ID: crypto.ID("ses_"), Account: a.ID, App: app, CreatedMs: now, LastSeenMs: now,
		ExpiresMs: expires, IdleMs: idleMs, Remember: policy.Mode, IPHash: s.cfg.DataKey.IPHash(ip), UserAgent: ua, Pending: pending, AMR: amr}
	key := crypto.HashToken(tok)
	if err := store.PutAs(ctx, s.st, kindSession, key, sess); err != nil {
		return "", nil, err
	}
	sess.Key = key
	return tok, sess, s.addToIndex(ctx, kindSessionIdx, a.ID, key)
}

var errNoSession = aerr(401, "unauthorized", "Sign in to continue.")

// Authenticate resolves a session token. It refuses expired, idle, banned or deleted sessions. Pending sessions
// are returned (callers decide what a pending session may do; see RequireFull).
func (s *Service) Authenticate(ctx context.Context, tok string) (*Session, *Account, error) {
	if !strings.HasPrefix(tok, "rxa_s_") {
		return nil, nil, errNoSession
	}
	key := crypto.HashToken(tok)
	var sess Session
	ok, err := store.GetAs(ctx, s.st, kindSession, key, &sess)
	if err != nil {
		return nil, nil, err
	}
	now := s.nowMs()
	idleLimit := SessionIdle.Milliseconds()
	if sess.IdleMs < 0 {
		idleLimit = 0
	} else if sess.IdleMs > 0 {
		idleLimit = sess.IdleMs
	}
	expired := sess.ExpiresMs > 0 && now > sess.ExpiresMs
	idleExpired := idleLimit > 0 && now-sess.LastSeenMs > idleLimit
	if !ok || expired || idleExpired {
		if ok {
			s.deleteSession(ctx, &sess)
		}
		return nil, nil, errNoSession
	}
	a, err := s.loadAccount(ctx, sess.Account)
	if err != nil {
		s.deleteSession(ctx, &sess)
		return nil, nil, errNoSession
	}
	if e := s.statusError(a); e != nil {
		return nil, nil, e
	}
	if now-sess.LastSeenMs > 60_000 {
		sess.LastSeenMs = now
		_ = store.PutAs(ctx, s.st, kindSession, key, &sess)
	}
	sess.Key = key
	return &sess, a, nil
}

// RequireFull refuses sessions with pending steps.
func RequireFull(sess *Session) error {
	if !sess.Full() {
		e := aerr(403, "pending_steps", "Finish setting up your account first: "+strings.Join(sess.Pending, ", ")+".")
		return e
	}
	return nil
}

func (s *Service) statusError(a *Account) *Error {
	if a.Status == StatusBanned {
		if a.BannedUntilMs != 0 && s.nowMs() >= a.BannedUntilMs {
			return nil
		}
		msg := "This Red-XAI Account is banned"
		if a.BannedUntilMs != 0 {
			msg += " until " + msToUTC(a.BannedUntilMs)
		}
		if a.BanReason != "" {
			msg += ". Reason: " + a.BanReason
		}
		return aerr(403, "banned", msg+".")
	}
	return nil
}

func (s *Service) deleteSession(ctx context.Context, sess *Session) {
	key := sess.Key
	if key == "" {
		return
	}
	_ = s.st.Delete(ctx, kindSession, key)
	_ = s.removeFromIndex(ctx, kindSessionIdx, sess.Account, key)
}

// Logout ends one session.
func (s *Service) Logout(ctx context.Context, sess *Session) {
	s.deleteSession(ctx, sess)
}

func (s *Service) clearPending(ctx context.Context, sess *Session, step string) error {
	sess.Pending = without(sess.Pending, step)
	return store.PutAs(ctx, s.st, kindSession, sess.Key, sess)
}

// SessionView is a listed session.
type SessionView struct {
	ID         string `json:"id"`
	App        string `json:"app"`
	CreatedMs  int64  `json:"createdMs"`
	LastSeenMs int64  `json:"lastSeenMs"`
	ExpiresMs  int64  `json:"expiresMs"`
	Remember   string `json:"remember,omitempty"`
	UserAgent  string `json:"userAgent"`
	Current    bool   `json:"current"`
}

func (s *Service) sessionsOf(ctx context.Context, account string) ([]*Session, error) {
	keys, err := s.indexItems(ctx, kindSessionIdx, account)
	if err != nil {
		return nil, err
	}
	var out []*Session
	for _, k := range keys {
		var sess Session
		ok, err := store.GetAs(ctx, s.st, kindSession, k, &sess)
		if err != nil {
			return nil, err
		}
		if ok {
			sess.Key = k
			out = append(out, &sess)
		}
	}
	return out, nil
}

// Sessions lists the account's sessions.
func (s *Service) Sessions(ctx context.Context, cur *Session) ([]SessionView, error) {
	l, err := s.sessionsOf(ctx, cur.Account)
	if err != nil {
		return nil, err
	}
	out := []SessionView{}
	for _, x := range l {
		out = append(out, SessionView{ID: x.ID, App: x.App, CreatedMs: x.CreatedMs, LastSeenMs: x.LastSeenMs, ExpiresMs: x.ExpiresMs, Remember: x.Remember, UserAgent: x.UserAgent, Current: x.Key == cur.Key})
	}
	return out, nil
}

// RevokeSession ends one of the account's sessions by its public id.
func (s *Service) RevokeSession(ctx context.Context, cur *Session, id string) error {
	l, err := s.sessionsOf(ctx, cur.Account)
	if err != nil {
		return err
	}
	for _, x := range l {
		if x.ID == id {
			s.deleteSession(ctx, x)
			return nil
		}
	}
	return errNotFound
}

// RevokeAll ends every session and refresh token of the account, except keep (a session key, may be "").
func (s *Service) RevokeAll(ctx context.Context, account, keep string) error {
	l, err := s.sessionsOf(ctx, account)
	if err != nil {
		return err
	}
	for _, x := range l {
		if x.Key != keep {
			s.deleteSession(ctx, x)
		}
	}
	return s.revokeRefreshForAccount(ctx, account)
}
