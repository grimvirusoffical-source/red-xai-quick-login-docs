package racore

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
)

// ---- identity vendor (stub seam)

// ErrVendorNotConfigured is returned by NoIDVendor.
var ErrVendorNotConfigured = errors.New("no identity-verification vendor is configured")

// IDResult is what a vendor says about one identity check. Admins see only this, never images.
type IDResult struct {
	Status         string // pending | verified | failed
	NameOnDocument string
	Over18         bool
	AgeBucket      string // coarse age bucket ("18-24", ...); the date of birth itself is never kept
}

// SelfieResult is a vendor's liveness and face-match answer.
type SelfieResult struct {
	Status    string // pending | verified | failed
	MatchesID bool
}

// IDVendor is the seam to an ID-verification vendor (SPEC §6, D3). No real vendor is wired.
type IDVendor interface {
	StartID(ctx context.Context, account int64, legalName string) (ref string, err error)
	IDResult(ctx context.Context, ref string) (IDResult, error)
	StartSelfie(ctx context.Context, account int64, idRef string) (ref string, err error)
	SelfieResult(ctx context.Context, ref string) (SelfieResult, error)
}

// NoIDVendor refuses everything (the default).
type NoIDVendor struct{}

func (NoIDVendor) StartID(context.Context, int64, string) (string, error) {
	return "", ErrVendorNotConfigured
}
func (NoIDVendor) IDResult(context.Context, string) (IDResult, error) {
	return IDResult{}, ErrVendorNotConfigured
}
func (NoIDVendor) StartSelfie(context.Context, int64, string) (string, error) {
	return "", ErrVendorNotConfigured
}
func (NoIDVendor) SelfieResult(context.Context, string) (SelfieResult, error) {
	return SelfieResult{}, ErrVendorNotConfigured
}

// FakeIDVendor is an in-memory vendor for tests and the local demo. It verifies nothing: results
// are whatever the test (or the demo) sets. It is NOT an identity check.
type FakeIDVendor struct {
	mu      sync.Mutex
	n       int
	ids     map[string]IDResult
	selfies map[string]SelfieResult
	// Auto, when set, answers every check at once with this result (the demo uses it).
	AutoID     *IDResult
	AutoSelfie *SelfieResult
}

// NewFakeIDVendor returns an empty fake.
func NewFakeIDVendor() *FakeIDVendor {
	return &FakeIDVendor{ids: map[string]IDResult{}, selfies: map[string]SelfieResult{}}
}

func (f *FakeIDVendor) StartID(_ context.Context, account int64, legalName string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	ref := fmt.Sprintf("fakeid_%d_%d", account, f.n)
	r := IDResult{Status: "pending"}
	if f.AutoID != nil {
		r = *f.AutoID
	}
	f.ids[ref] = r
	return ref, nil
}

func (f *FakeIDVendor) IDResult(_ context.Context, ref string) (IDResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.ids[ref]
	if !ok {
		return IDResult{}, errors.New("unknown reference")
	}
	return r, nil
}

// SetID sets the result of an ID check (test helper).
func (f *FakeIDVendor) SetID(ref string, r IDResult) { f.mu.Lock(); f.ids[ref] = r; f.mu.Unlock() }

func (f *FakeIDVendor) StartSelfie(_ context.Context, account int64, idRef string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	ref := fmt.Sprintf("fakeselfie_%d_%d", account, f.n)
	r := SelfieResult{Status: "pending"}
	if f.AutoSelfie != nil {
		r = *f.AutoSelfie
	}
	f.selfies[ref] = r
	return ref, nil
}

func (f *FakeIDVendor) SelfieResult(_ context.Context, ref string) (SelfieResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.selfies[ref]
	if !ok {
		return SelfieResult{}, errors.New("unknown reference")
	}
	return r, nil
}

// SetSelfie sets the result of a selfie check (test helper).
func (f *FakeIDVendor) SetSelfie(ref string, r SelfieResult) {
	f.mu.Lock()
	f.selfies[ref] = r
	f.mu.Unlock()
}

// ---- link checker (ads)

// LinkChecker validates the destination of an ad. A real one resolves redirects and asks a
// reputation service; OfflineLinkChecker only applies syntax and scheme rules.
type LinkChecker interface {
	// Check returns the final URL to store (after any redirect resolution) or an error to refuse.
	Check(ctx context.Context, raw string) (final string, err error)
}

// OfflineLinkChecker applies the static rules of SPEC §15.2. It does not touch the network, so a
// redirect to a bad place is NOT detected: that needs a real checker (listed in STATUS.md).
type OfflineLinkChecker struct{}

var blockedExt = []string{".exe", ".dmg", ".pkg", ".msi", ".app", ".apk", ".jar", ".sh", ".command", ".bat", ".scr", ".zip", ".iso", ".deb", ".rpm", ".ps1"}

// ValidateAdLink applies the static link rules.
func ValidateAdLink(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) == 0 || len(raw) > 2000 {
		return "", errors.New("the link must be 1 to 2000 characters")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", errors.New("the link is not a valid URL")
	}
	if u.Scheme != "https" {
		return "", errors.New("the link must start with https://")
	}
	if u.User != nil {
		return "", errors.New("the link must not contain a user name or password")
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || !strings.Contains(host, ".") || host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return "", errors.New("the link must point to a public website")
	}
	if isIPLiteral(host) {
		return "", errors.New("the link must use a domain name, not an IP address")
	}
	lp := strings.ToLower(u.Path)
	for _, e := range blockedExt {
		if strings.HasSuffix(lp, e) {
			return "", fmt.Errorf("links to %s downloads are not allowed", e)
		}
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("the link contains control characters")
		}
	}
	return u.String(), nil
}

func isIPLiteral(h string) bool {
	if strings.Contains(h, ":") { // IPv6
		return true
	}
	parts := strings.Split(h, ".")
	if len(parts) != 4 {
		return false
	}
	for _, p := range parts {
		if p == "" {
			return false
		}
		for _, c := range p {
			if c < '0' || c > '9' {
				return false
			}
		}
	}
	return true
}

func (OfflineLinkChecker) Check(_ context.Context, raw string) (string, error) {
	return ValidateAdLink(raw)
}
