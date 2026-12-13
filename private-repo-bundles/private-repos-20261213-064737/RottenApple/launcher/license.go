package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"rottenapple/rarxai"
)

// Paid installs (Core Purchases). The store's signed status ticket lists the paid apps (PaidApps); the
// signed-in account's signed license ticket (GET /v1/me/licenses, RARXAI-LICENSE-v1, 30 days) lists the apps
// it owns. A paid app installs and starts only while a license ticket that verifies against the pinned store
// key, has not expired, and lists the app is cached in <Dir>/license.json. Offline, the cached ticket keeps
// working until it expires. Signing out (or signing in as someone else) drops it. Free apps, and launchers
// without a pinned store key (development), are not affected.

// ErrNoLicense is returned when a paid app has no current license for the signed-in account.
var ErrNoLicense = errors.New("this is a paid app and this launcher has no license for it")

// DefaultLicenseMaxAge is how long a cached license ticket is reused without asking the store again.
const DefaultLicenseMaxAge = time.Hour

func (l *Launcher) licensePath() string { return filepath.Join(l.Dir, "license.json") }

// SetLicense verifies a signed license ticket and caches it unless the cached one is newer.
func (l *Launcher) SetLicense(s *rarxai.Signed) (*rarxai.LicenseTicket, error) {
	if len(l.StoreKeys) == 0 {
		return nil, errors.New("no store key is pinned")
	}
	t, err := rarxai.VerifyLicense(l.StoreKeys, s)
	if err != nil {
		return nil, err
	}
	l.licMu.Lock()
	defer l.licMu.Unlock()
	if cur, err := l.cachedLicenseLocked(); err == nil && cur != nil && cur.Account == t.Account && cur.IssuedMs > t.IssuedMs {
		return cur, nil
	}
	b, _ := json.Marshal(s)
	if err := os.MkdirAll(l.Dir, 0o700); err != nil {
		return nil, err
	}
	if err := writeFileAtomic(l.licensePath(), b, 0o600); err != nil {
		return nil, err
	}
	return t, nil
}

// ClearLicense forgets the cached license ticket (sign-out, or a different account signed in).
func (l *Launcher) ClearLicense() {
	l.licMu.Lock()
	defer l.licMu.Unlock()
	os.Remove(l.licensePath())
}

func (l *Launcher) cachedLicenseLocked() (*rarxai.LicenseTicket, error) {
	b, err := os.ReadFile(l.licensePath())
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s rarxai.Signed
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("license cache: %w", err)
	}
	return rarxai.VerifyLicense(l.StoreKeys, &s)
}

// License returns the cached license ticket (nil = none; an error = it does not verify).
func (l *Launcher) License() (*rarxai.LicenseTicket, error) {
	if len(l.StoreKeys) == 0 {
		return nil, nil
	}
	l.licMu.Lock()
	defer l.licMu.Unlock()
	return l.cachedLicenseLocked()
}

// RefreshLicense fetches a new license ticket when the cached one is missing, older than LicenseMaxAge, or
// expired. A fetch that fails leaves the cache deciding (offline); one that returns a ticket that does not
// verify is an error.
func (l *Launcher) RefreshLicense(ctx context.Context) error {
	if len(l.StoreKeys) == 0 || l.LicenseSource == nil {
		return nil
	}
	maxAge := l.LicenseMaxAge
	if maxAge <= 0 {
		maxAge = DefaultLicenseMaxAge
	}
	now := l.now().UnixMilli()
	if t, err := l.License(); err == nil && t != nil && t.Valid(now) && now-t.IssuedMs < maxAge.Milliseconds() {
		return nil
	}
	c, cancel := context.WithTimeout(ctx, statusFetchTimeout)
	defer cancel()
	s, err := l.LicenseSource(c)
	if err != nil || s == nil {
		return nil // offline or signed out: the cache decides
	}
	if _, err := l.SetLicense(s); err != nil {
		return fmt.Errorf("the store's license ticket does not verify: %w", err)
	}
	return nil
}

// IsPaidApp reports whether the store's signed status ticket lists the app as paid.
func (l *Launcher) IsPaidApp(appID string) bool {
	if len(l.StoreKeys) == 0 {
		return false
	}
	t, _, err := l.Status()
	return err == nil && t != nil && t.IsPaid(appID)
}

// CheckLicense refuses a paid app without a current license (install and start). Free apps pass.
func (l *Launcher) CheckLicense(ctx context.Context, appID string) error {
	if !l.IsPaidApp(appID) {
		return nil
	}
	if err := l.RefreshLicense(ctx); err != nil {
		return err
	}
	t, err := l.License()
	switch {
	case err != nil:
		return fmt.Errorf("%w: the cached license does not verify (%v); sign in to the store again", ErrNoLicense, err)
	case t == nil:
		return fmt.Errorf("%w: sign in to the store with the account that bought it", ErrNoLicense)
	case !t.Valid(l.now().UnixMilli()):
		return fmt.Errorf("%w: the license expired; connect to the store to renew it", ErrNoLicense)
	case !t.Has(appID):
		return fmt.Errorf("%w: the signed-in account does not own %s; buy it in the store", ErrNoLicense, appID)
	}
	return nil
}

// Licenses fetches the signed-in account's signed license ticket (GET /v1/me/licenses). Verified by
// Launcher.SetLicense.
func (c *StoreClient) Licenses(ctx context.Context) (*rarxai.Signed, error) {
	if c.Token == "" {
		return nil, errors.New("not signed in")
	}
	resp, err := c.req(ctx, "GET", "/v1/me/licenses", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, c.readErr(resp)
	}
	var s rarxai.Signed
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&s); err != nil {
		return nil, err
	}
	return &s, nil
}
