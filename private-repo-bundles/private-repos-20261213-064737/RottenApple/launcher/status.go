package launcher

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"rottenapple/rarxai"
)

// Store receipts and the status ticket (SPEC §7.6, §8.2, §8.5).
//
// When the launcher pins a store key (Launcher.StoreKeys), every store install needs a review receipt for
// exactly that build, and the newest status ticket the launcher has seen decides whether a certificate,
// build or app is revoked: a revoked one is not installed and is not started. The ticket is cached in
// <Dir>/status.json so the decision also holds offline.

// ErrRevoked is returned when the store has revoked the app, its build or its signing certificate.
var ErrRevoked = errors.New("the store has revoked this app")

// ErrNoReceipt is returned when a store install arrives without a valid review receipt.
var ErrNoReceipt = errors.New("the package has no valid review receipt from the store")

// StatusState describes how current the cached status ticket is.
type StatusState string

const (
	StatusNone  StatusState = "none"  // never fetched
	StatusFresh StatusState = "fresh" // within its life
	StatusGrace StatusState = "grace" // expired, within the offline grace
	StatusStale StatusState = "stale" // beyond the offline grace: reconnect to the store
)

func (l *Launcher) statusPath() string { return filepath.Join(l.Dir, "status.json") }

// SetStatus verifies a signed status ticket against the pinned store keys and caches it, unless the
// cached one is newer (an old ticket replayed by a network attacker cannot un-revoke anything).
func (l *Launcher) SetStatus(s *rarxai.Signed) (*rarxai.StatusTicket, error) {
	if len(l.StoreKeys) == 0 {
		return nil, errors.New("no store key is pinned")
	}
	t, err := rarxai.VerifyStatus(l.StoreKeys, s)
	if err != nil {
		return nil, err
	}
	l.statusMu.Lock()
	defer l.statusMu.Unlock()
	if cur, _, err := l.cachedStatusLocked(); err == nil && cur != nil && cur.IssuedMs >= t.IssuedMs {
		return cur, nil
	}
	b, _ := json.Marshal(s)
	if err := os.MkdirAll(l.Dir, 0o700); err != nil {
		return nil, err
	}
	if err := writeFileAtomic(l.statusPath(), b, 0o600); err != nil {
		return nil, err
	}
	return t, nil
}

func (l *Launcher) cachedStatusLocked() (*rarxai.StatusTicket, *rarxai.Signed, error) {
	b, err := os.ReadFile(l.statusPath())
	if os.IsNotExist(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var s rarxai.Signed
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, nil, fmt.Errorf("status cache: %w", err)
	}
	t, err := rarxai.VerifyStatus(l.StoreKeys, &s)
	if err != nil {
		return nil, nil, fmt.Errorf("status cache: %w", err)
	}
	return t, &s, nil
}

// Status returns the cached ticket and how current it is.
func (l *Launcher) Status() (*rarxai.StatusTicket, StatusState, error) {
	if len(l.StoreKeys) == 0 {
		return nil, StatusNone, nil
	}
	l.statusMu.Lock()
	t, _, err := l.cachedStatusLocked()
	l.statusMu.Unlock()
	if err != nil || t == nil {
		return nil, StatusNone, err
	}
	fresh, grace := t.Fresh(l.now())
	switch {
	case fresh:
		return t, StatusFresh, nil
	case grace:
		return t, StatusGrace, nil
	}
	return t, StatusStale, nil
}

// MegaFromStatus reports whether the store's signed status ticket (fresh or within the offline grace)
// lists the app as made by a team holding the Mega license. No pinned key, no ticket, a stale ticket or a
// cache that does not verify all mean no: the Rotten Apple splash plays.
func (l *Launcher) MegaFromStatus(appID string) bool {
	if len(l.StoreKeys) == 0 {
		return false
	}
	t, st, err := l.Status()
	if err != nil || t == nil || (st != StatusFresh && st != StatusGrace) {
		return false
	}
	return t.Mega(appID)
}

// revokedReason says why the store revoked this app, build or certificate ("" = not revoked). Without a
// pinned store key there is no ticket and nothing is revoked by it. A cache that no longer verifies fails
// closed.
func (l *Launcher) revokedReason(appID, payloadRoot string, certs []string) string {
	if l.Revoked != nil {
		for _, c := range certs {
			if c != "" && l.Revoked(c) {
				return "certificate revoked"
			}
		}
	}
	if len(l.StoreKeys) == 0 {
		return ""
	}
	t, _, err := l.Status()
	if err != nil {
		return "the cached status ticket does not verify; reconnect to the store"
	}
	if t == nil {
		return ""
	}
	return t.RevokedReason(appID, payloadRoot, certs)
}

// RevokedReason says whether an installed app may no longer start, and why ("" = it may).
func (l *Launcher) RevokedReason(in *Installed) string {
	return l.revokedReason(in.AppID, in.PayloadRoot, []string{in.Signer})
}

// revokedChain is the ChainPolicy hook: a certificate anywhere in the chain revoked by the hook or the
// cached ticket.
func (l *Launcher) revokedChain(fp string) bool {
	if l.Revoked != nil && l.Revoked(fp) {
		return true
	}
	if len(l.StoreKeys) == 0 {
		return false
	}
	t, _, err := l.Status()
	if err != nil {
		return true
	}
	return t != nil && t.RevokedReason("", "", []string{fp}) != ""
}

// checkReceipt enforces the review receipt rule for one verified manifest.
// It also returns the store-confirmed age rating the receipt carries ("" = none).
func (l *Launcher) checkReceipt(m *rarxai.Manifest, o InstallOptions) (bool, string, error) {
	ok, r, err := l.checkReceiptFull(m, o)
	if r == nil {
		return ok, "", err
	}
	return ok, r.AgeRating, err
}

func (l *Launcher) checkReceiptFull(m *rarxai.Manifest, o InstallOptions) (bool, *rarxai.ReviewReceipt, error) {
	if o.Receipt == nil {
		switch {
		case o.Local && !l.Production:
			return false, nil, nil // a developer's own file on a development launcher; shown as "not reviewed"
		case len(l.StoreKeys) == 0 && !l.Production:
			return false, nil, nil // no store key pinned (development); nothing to check against
		}
		return false, nil, ErrNoReceipt
	}
	if len(l.StoreKeys) == 0 {
		if !l.Production {
			return false, nil, nil // development launcher with no pinned store key: nothing to check it against
		}
		return false, nil, fmt.Errorf("%w: no store key is pinned to check it with", ErrNoReceipt)
	}
	r, err := rarxai.VerifyReceipt(l.StoreKeys, o.Receipt, m)
	if err != nil {
		return false, nil, fmt.Errorf("%w: %v", ErrNoReceipt, err)
	}
	return true, r, nil
}

// EntitledServices is the set of services an app's session may use (docs/SDK_LEVELS.md §3 layer 2):
// declared in its signed manifest, approved in its review receipt (store builds), and not suspended
// by the current signed status ticket (a team whose level dropped).
func (l *Launcher) EntitledServices(in *Installed) map[string]bool {
	out := map[string]bool{}
	for _, id := range in.Services {
		out[id] = true
	}
	if in.Reviewed && in.ReviewedServices != nil {
		ok := map[string]bool{}
		for _, id := range in.ReviewedServices {
			ok[id] = true
		}
		for id := range out {
			if !ok[id] {
				delete(out, id)
			}
		}
	}
	t, _, _ := l.Status()
	for _, id := range t.SuspendedFor(in.AppID) {
		delete(out, id)
	}
	return out
}

// EffectiveRating is the age rating the launcher enforces for an installed app (QA B11): the strictest
// of the manifest's own rating, the store-confirmed rating in its review receipt, and the store's current
// rating in the signed status ticket (a listing raised after install). The manifest alone is never
// trusted to lower it.
func (l *Launcher) EffectiveRating(in *Installed) string {
	t, _, _ := l.Status()
	return rarxai.HighestRating(in.AgeRating, in.StoreRating, t.Rating(in.AppID))
}

// ParseStoreKey reads a hex Ed25519 public key (what `ra-core store-keygen` prints).
func ParseStoreKey(hexKey string) (ed25519.PublicKey, error) {
	k, err := hex.DecodeString(strings.TrimSpace(hexKey))
	if err != nil || len(k) != ed25519.PublicKeySize {
		return nil, errors.New("store key: not a hex Ed25519 public key")
	}
	return ed25519.PublicKey(k), nil
}

// DefaultStatusMaxAge is how long a cached status ticket is reused on relaunch without asking the store.
const DefaultStatusMaxAge = 60 * time.Second

// statusFetchTimeout bounds the refresh on launch so an unreachable store does not hang the start.
const statusFetchTimeout = 5 * time.Second

// ErrStatusStale is returned when a store-reviewed app would start on a status ticket that is missing or
// past its offline grace: the launcher cannot know whether the app was revoked.
var ErrStatusStale = errors.New("the launcher has not been able to check this app's status with the store")

// RefreshStatus fetches and caches a new status ticket when the cached one is older than StatusMaxAge
// (QA B6). Policy:
//   - online: a ticket that verifies replaces the cache (never an older one); one that does not verify is
//     an error and nothing starts;
//   - offline (the fetch fails): the cached ticket keeps deciding while it is fresh (rarxai.StatusTicketTTL)
//     or within rarxai.StatusOfflineGrace after it expired;
//   - beyond that, or with no ticket at all, store-reviewed apps do not start (checkStatusForStart).
//
// Without a pinned store key or a StatusSource it does nothing.
func (l *Launcher) RefreshStatus(ctx context.Context) error {
	if len(l.StoreKeys) == 0 || l.StatusSource == nil {
		return nil
	}
	maxAge := l.StatusMaxAge
	if maxAge <= 0 {
		maxAge = DefaultStatusMaxAge
	}
	if t, st, err := l.Status(); err == nil && t != nil && st == StatusFresh && l.now().UnixMilli()-t.IssuedMs < maxAge.Milliseconds() {
		return nil
	}
	c, cancel := context.WithTimeout(ctx, statusFetchTimeout)
	defer cancel()
	s, err := l.StatusSource(c)
	if err != nil {
		return nil // offline: the cached ticket decides (checkStatusForStart)
	}
	if _, err := l.SetStatus(s); err != nil {
		return fmt.Errorf("the store's status ticket does not verify: %w", err)
	}
	return nil
}

// checkStatusForStart refuses to start a store-reviewed app when there is no usable ticket: none was ever
// fetched (or the cache was deleted), or the newest one is past its offline grace. Apps installed from a
// local file on a development launcher are not affected; nor is a launcher without a pinned store key.
func (l *Launcher) checkStatusForStart(in *Installed) error {
	if len(l.StoreKeys) == 0 || !in.Reviewed {
		return nil
	}
	_, st, err := l.Status()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrStatusStale, err)
	}
	switch st {
	case StatusFresh, StatusGrace:
		return nil
	case StatusNone:
		return fmt.Errorf("%w: no status ticket yet; connect to the store once", ErrStatusStale)
	}
	return fmt.Errorf("%w: the last check is more than %d days old; connect to the store", ErrStatusStale, int(rarxai.StatusOfflineGrace/(24*time.Hour)))
}

// CheckStart is what every launch runs before the revocation check: refresh the ticket (or fall back to
// the cache), then make sure the cache is usable for this app.
func (l *Launcher) CheckStart(ctx context.Context, in *Installed) error {
	if err := l.RefreshStatus(ctx); err != nil {
		return err
	}
	return l.checkStatusForStart(in)
}
