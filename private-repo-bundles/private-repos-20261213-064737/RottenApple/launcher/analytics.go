package launcher

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Analytics (SPEC §18, group C). The launcher is the choke point: events are checked here, on the
// user's computer, before anything is buffered, so "no free text, no PII" is enforced where the data
// starts. What is NOT built: the upload endpoint and server-side storage. Aggregate() is the k >= 5
// rule as code so the server can use the same function.

// MinCohort is the k-anonymity floor: a cut with fewer distinct installs is hidden (SPEC §18.3).
const MinCohort = 5

var (
	eventNameRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	propKeyRe   = regexp.MustCompile(`^[a-z][a-z0-9_]{0,29}$`)
	// A string property is a short token from the developer's own vocabulary ("level_3", "dark_mode"),
	// never a sentence, an address or an id.
	propValRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,31}$`)
	longDigits = regexp.MustCompile(`[0-9]{7,}`)
)

// Event is one validated analytics event.
type Event struct {
	App     string                 `json:"app"`
	Name    string                 `json:"name"`
	Props   map[string]interface{} `json:"props,omitempty"`
	TimeMs  int64                  `json:"timeMs"`
	Install string                 `json:"install"` // random install id (resettable); never a device or account id
	Session string                 `json:"session"`
}

var (
	ErrNoConsent   = errors.New("the user has not allowed usage statistics for this app")
	ErrBadEvent    = errors.New("event rejected")
	ErrRateLimited = errors.New("too many events")
)

// Analytics validates, rate-limits and buffers events.
type Analytics struct {
	Now func() time.Time
	// Allowed is the set of event names a developer declared for an app; nil means "any well-formed name".
	Allowed func(app string) map[string]bool
	// Consent reports whether the user allows group C for this app (the launcher.analytics setting).
	Consent func(app string) bool
	// RatePerSec bounds events per app (default 20).
	RatePerSec int

	mu      sync.Mutex
	install string
	buf     []Event
	bucket  map[string]*tokenBucket
}

type tokenBucket struct {
	tokens float64
	last   time.Time
}

func (a *Analytics) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

// InstallID returns the random install id, creating it on first use.
func (a *Analytics) InstallID() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.install == "" {
		a.install = newID()
	}
	return a.install
}

// ResetInstallID is Settings → Privacy → "Reset install ID": new id, buffered events dropped.
func (a *Analytics) ResetInstallID() {
	a.mu.Lock()
	a.install = newID()
	a.buf = nil
	a.mu.Unlock()
}

// DeleteLocal drops everything still buffered ("Delete my analytics data", the local part).
func (a *Analytics) DeleteLocal() {
	a.mu.Lock()
	a.buf = nil
	a.mu.Unlock()
}

func newID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func looksLikePII(s string) bool {
	return strings.Contains(s, "@") || strings.Contains(s, "/") || strings.Contains(s, "\\") || longDigits.MatchString(s) || strings.Contains(s, "://")
}

// Track checks and buffers one event for the app's session.
func (a *Analytics) Track(app, session, name string, props map[string]interface{}) error {
	if a.Consent == nil || !a.Consent(app) {
		return ErrNoConsent
	}
	if !eventNameRe.MatchString(name) {
		return fmt.Errorf("%w: event names are lower_snake_case, 40 characters at most", ErrBadEvent)
	}
	if a.Allowed != nil {
		if al := a.Allowed(app); al != nil && !al[name] {
			return fmt.Errorf("%w: %q is not one of the events this app declared", ErrBadEvent, name)
		}
	}
	if len(props) > 20 {
		return fmt.Errorf("%w: at most 20 properties", ErrBadEvent)
	}
	clean := map[string]interface{}{}
	for k, v := range props {
		if !propKeyRe.MatchString(k) {
			return fmt.Errorf("%w: property name %q", ErrBadEvent, k)
		}
		switch x := v.(type) {
		case bool:
			clean[k] = x
		case float64:
			if x != x || x > 1e12 || x < -1e12 { // NaN or silly
				return fmt.Errorf("%w: property %q is not a sane number", ErrBadEvent, k)
			}
			clean[k] = x
		case int:
			clean[k] = float64(x)
		case string:
			if !propValRe.MatchString(x) || looksLikePII(x) {
				return fmt.Errorf("%w: property %q must be a short lowercase token, not free text", ErrBadEvent, k)
			}
			clean[k] = x
		default:
			return fmt.Errorf("%w: property %q has an unsupported type", ErrBadEvent, k)
		}
	}
	if !a.allow(app) {
		return ErrRateLimited
	}
	id := a.InstallID()
	a.mu.Lock()
	a.buf = append(a.buf, Event{App: app, Name: name, Props: clean, TimeMs: a.now().UnixMilli(), Install: id, Session: session})
	if len(a.buf) > 5000 { // bounded: oldest go
		a.buf = a.buf[len(a.buf)-5000:]
	}
	a.mu.Unlock()
	return nil
}

func (a *Analytics) allow(app string) bool {
	rate := float64(a.RatePerSec)
	if rate <= 0 {
		rate = 20
	}
	now := a.now()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.bucket == nil {
		a.bucket = map[string]*tokenBucket{}
	}
	b := a.bucket[app]
	if b == nil {
		b = &tokenBucket{tokens: rate, last: now}
		a.bucket[app] = b
	}
	b.tokens += now.Sub(b.last).Seconds() * rate
	if b.tokens > rate {
		b.tokens = rate
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// Flush returns and clears the buffer (the caller would upload it; that server is not built).
func (a *Analytics) Flush() []Event {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.buf
	a.buf = nil
	return out
}

// Pending is the number of buffered events.
func (a *Analytics) Pending() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.buf)
}

// Cut is one row of an aggregate report.
type Cut struct {
	Event    string `json:"event"`
	Key      string `json:"key,omitempty"`   // property name the cut is by ("" = whole event)
	Value    string `json:"value,omitempty"` // property value
	Events   int    `json:"events"`
	Installs int    `json:"installs"`
}

// Aggregate groups events by (event) and by (event, string property value) and drops every cut with
// fewer than k distinct installs. It never returns per-install data. k below MinCohort is raised.
func Aggregate(events []Event, k int) []Cut {
	if k < MinCohort {
		k = MinCohort
	}
	type key struct{ ev, prop, val string }
	counts := map[key]int{}
	users := map[key]map[string]bool{}
	add := func(kk key, install string) {
		counts[kk]++
		if users[kk] == nil {
			users[kk] = map[string]bool{}
		}
		users[kk][install] = true
	}
	for _, e := range events {
		add(key{e.Name, "", ""}, e.Install)
		for p, v := range e.Props {
			if s, ok := v.(string); ok {
				add(key{e.Name, p, s}, e.Install)
			}
		}
	}
	var out []Cut
	for kk, n := range counts {
		if len(users[kk]) < k {
			continue
		}
		out = append(out, Cut{Event: kk.ev, Key: kk.prop, Value: kk.val, Events: n, Installs: len(users[kk])})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Event != out[j].Event {
			return out[i].Event < out[j].Event
		}
		if out[i].Key != out[j].Key {
			return out[i].Key < out[j].Key
		}
		return out[i].Value < out[j].Value
	})
	return out
}
