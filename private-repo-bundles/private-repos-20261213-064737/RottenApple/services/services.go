// Package services is the Rotten Apple service catalog (SPEC §9.1) and the rules that decide
// which services a build may use (SPEC §9.5 layers 1 and 2, §9.6).
//
// It has no dependencies on the rest of the project so that the packer (rarxai), the Quick
// Launch client and ra-core all apply exactly the same rules.
package services

import (
	"bytes"
	"fmt"
	"io"
	"sort"
	"strings"
)

// Risk is the risk class of a service (SPEC §9.1).
type Risk string

const (
	RiskLow        Risk = "low"
	RiskMedium     Risk = "medium"
	RiskHigh       Risk = "high"
	RiskRestricted Risk = "restricted"
)

// Def describes one service.
type Def struct {
	ID    string
	Risk  Risk
	Level int // unlock level that grants it: 1..3 by rule, 4 = manual approval only
	// Methods are launcher IPC method names (SPEC §10.6) that belong to the service. The static
	// scan looks for them as quoted strings.
	Methods []string
}

// Catalog is the v1 service list from SPEC §9.1. Order is stable.
var Catalog = []Def{
	{ID: "launcher.settings", Risk: RiskLow, Level: 1, Methods: []string{"settings.schema", "settings.get", "settings.set", "settings.list", "settings.onChange"}},
	{ID: "launcher.window", Risk: RiskLow, Level: 1, Methods: []string{"window.claim", "window.ack", "window.exitRequested", "window.minimizeRequested", "window.fullscreenRequested"}},
	{ID: "store.listing", Risk: RiskLow, Level: 1, Methods: []string{"listing.get"}},
	{ID: "crash", Risk: RiskLow, Level: 1, Methods: []string{"crash.report", "crash.breadcrumb"}},
	{ID: "notifications", Risk: RiskMedium, Level: 2, Methods: []string{"notifications.request", "notifications.schedule", "notifications.cancel"}},
	{ID: "analytics", Risk: RiskMedium, Level: 2, Methods: []string{"analytics.event", "analytics.screen", "analytics.setUserProperty", "analytics.flush"}},
	{ID: "updates", Risk: RiskMedium, Level: 2, Methods: []string{"updates.status"}},
	{ID: "license", Risk: RiskMedium, Level: 2, Methods: []string{"license.check"}},
	{ID: "coreplayers", Risk: RiskMedium, Level: 2, Methods: []string{"coreplayers.profile", "coreplayers.achievements", "coreplayers.leaderboard", "coreplayers.friends", "coreplayers.cloudsave", "coreplayers.presence"}},
	{ID: "remoteconfig", Risk: RiskMedium, Level: 2, Methods: []string{"config.get"}},
	{ID: "cloudsave", Risk: RiskMedium, Level: 2, Methods: []string{"cloudsave.get", "cloudsave.put"}},
	{ID: "redx", Risk: RiskLow, Level: 1, Methods: []string{"redx.status", "redx.connect"}},
	{ID: "gendragoon", Risk: RiskMedium, Level: 2, Methods: []string{"gendragoon.status", "gendragoon.connect"}},
	// data.redx is the app's own database workspace on the user's RedX, reached only through the launcher
	// (docs/CONNECT.md section 6). It is level 1 because RedX is the required database type and the workspace
	// is the app's own (PROPOSAL 6.2-a in the joint design; Josh confirms). data.storage is the optional
	// storage (Gendragoon or custom) behind that workspace.
	{ID: "data.redx", Risk: RiskLow, Level: 1, Methods: []string{"data.info", "data.get", "data.put", "data.delete", "data.query"}},
	{ID: "data.storage", Risk: RiskMedium, Level: 2, Methods: []string{"data.storageBind"}},
	{ID: "corepay", Risk: RiskHigh, Level: 3, Methods: []string{"pay.purchase", "pay.restore"}},
	{ID: "profile.read", Risk: RiskHigh, Level: 3, Methods: []string{"profile.read"}},
	{ID: "background", Risk: RiskHigh, Level: 3, Methods: []string{"background.register"}},
	{ID: "music.api", Risk: RiskHigh, Level: 3, Methods: []string{"music.play", "music.catalog"}},
	{ID: "ai.gateway", Risk: RiskHigh, Level: 3, Methods: []string{"ai.complete"}},
	{ID: "ads", Risk: RiskHigh, Level: 3, Methods: []string{"ads.show"}},
	{ID: "realmoney", Risk: RiskRestricted, Level: 4, Methods: []string{"realmoney.session"}},
	{ID: "ai.unfiltered", Risk: RiskRestricted, Level: 4, Methods: []string{"ai.unfiltered"}},
	{ID: "hookup.data", Risk: RiskRestricted, Level: 4, Methods: []string{"hookup.match"}},
}

var byID = func() map[string]*Def {
	m := make(map[string]*Def, len(Catalog))
	for i := range Catalog {
		m[Catalog[i].ID] = &Catalog[i]
	}
	return m
}()

// Lookup returns the definition for id.
func Lookup(id string) (Def, bool) {
	d, ok := byID[id]
	if !ok {
		return Def{}, false
	}
	return *d, true
}

// Valid reports whether id is a catalog service.
func Valid(id string) bool { _, ok := byID[id]; return ok }

// Set is a set of service ids.
type Set map[string]struct{}

// NewSet builds a set. Duplicates collapse.
func NewSet(ids ...string) Set {
	s := Set{}
	for _, id := range ids {
		s[id] = struct{}{}
	}
	return s
}

// Has reports membership.
func (s Set) Has(id string) bool { _, ok := s[id]; return ok }

// Sorted returns the members in order.
func (s Set) Sorted() []string {
	out := make([]string, 0, len(s))
	for id := range s {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// ForLevel returns the services a team at the given level gets by rule: every service whose
// Level is <= level, except level-4 (restricted) services, which are only ever granted one by one
// by an admin (SPEC §9.2).
func ForLevel(level int) Set {
	s := Set{}
	for _, d := range Catalog {
		if d.Level <= 3 && d.Level <= level {
			s[d.ID] = struct{}{}
		}
	}
	return s
}

// Result is the outcome of checking a declared service list against what a team and key allow.
type Result struct {
	// Allowed services are declared, unlocked for the team and permitted by the key.
	Allowed []string
	// Pending services are valid but not yet unlocked for the team (SPEC §9.6): the upload is
	// accepted and the service does nothing until it is unlocked.
	Pending []string
	// Rejected services make the upload fail: unknown ids, or ids the key itself may not carry.
	Rejected []Rejection
}

// Rejection explains one refused service.
type Rejection struct {
	ID     string
	Reason string // "unknown_service" | "not_permitted_by_key"
}

// OK reports whether the upload may proceed (pending is fine, rejected is not).
func (r Result) OK() bool { return len(r.Rejected) == 0 }

// Check applies SPEC §9.5 layer 2 and §9.6.
//
//   - unknown ids are rejected;
//   - a service the key does not list (keyServices != nil) is rejected;
//   - a service the team has not unlocked is pending;
//   - everything else is allowed.
//
// keyServices == nil means "the key has no narrowing" (all of the team's unlocked set).
func Check(declared []string, teamUnlocked Set, keyServices Set) Result {
	var res Result
	seen := map[string]bool{}
	for _, id := range declared {
		if seen[id] {
			continue
		}
		seen[id] = true
		switch {
		case !Valid(id):
			res.Rejected = append(res.Rejected, Rejection{id, "unknown_service"})
		case keyServices != nil && !keyServices.Has(id):
			res.Rejected = append(res.Rejected, Rejection{id, "not_permitted_by_key"})
		case !teamUnlocked.Has(id):
			res.Pending = append(res.Pending, id)
		default:
			res.Allowed = append(res.Allowed, id)
		}
	}
	sort.Strings(res.Allowed)
	sort.Strings(res.Pending)
	sort.Slice(res.Rejected, func(i, j int) bool { return res.Rejected[i].ID < res.Rejected[j].ID })
	return res
}

// Effective is what a running key may use: the team's unlocked set intersected with the key's
// services (nil key set = all unlocked). It is what GET /v1/context reports (SPEC §9.3).
func Effective(teamUnlocked, keyServices Set) Set {
	out := Set{}
	for id := range teamUnlocked {
		if keyServices == nil || keyServices.Has(id) {
			out[id] = struct{}{}
		}
	}
	return out
}

// ---------------------------------------------------------------- static scan (layer 1)

// markers returns the byte strings that indicate use of a service.
func markers(d Def) []string {
	m := []string{"ra.svc." + d.ID}
	for _, meth := range d.Methods {
		m = append(m, `"`+meth+`"`)
	}
	return m
}

// Finding is one piece of evidence that a service is used.
type Finding struct {
	Service string
	File    string
	Marker  string
}

// Scanner searches byte streams for service markers. Use NewScanner.
type Scanner struct {
	markers []marker
	maxLen  int
	used    map[string]Finding
}

type marker struct {
	text  string
	bytes []byte
	id    string
}

// NewScanner builds a scanner over the whole catalog.
func NewScanner() *Scanner {
	s := &Scanner{used: map[string]Finding{}}
	for _, d := range Catalog {
		for _, m := range markers(d) {
			s.markers = append(s.markers, marker{text: m, bytes: []byte(m), id: d.ID})
			if len(m) > s.maxLen {
				s.maxLen = len(m)
			}
		}
	}
	return s
}

// ScanBytes scans one buffer.
func (s *Scanner) ScanBytes(file string, data []byte) {
	for _, m := range s.markers {
		if _, done := s.used[m.id]; done {
			continue
		}
		if bytes.Contains(data, m.bytes) {
			s.used[m.id] = Finding{Service: m.id, File: file, Marker: m.text}
		}
	}
}

// ScanReader scans a stream in 1 MiB blocks with overlap, so a marker split across a block
// boundary is still found. Reading stops after limit bytes (limit <= 0 = no limit).
func (s *Scanner) ScanReader(file string, r io.Reader, limit int64) error {
	const block = 1 << 20
	buf := make([]byte, 0, block+s.maxLen)
	tmp := make([]byte, block)
	var total int64
	for {
		n, err := r.Read(tmp)
		if n > 0 {
			total += int64(n)
			buf = append(buf, tmp[:n]...)
			s.ScanBytes(file, buf)
			if len(buf) > s.maxLen {
				keep := buf[len(buf)-(s.maxLen-1):]
				buf = append(buf[:0], keep...)
			}
		}
		if limit > 0 && total >= limit {
			return nil
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// Used returns the services found so far, with their first evidence.
func (s *Scanner) Used() []Finding {
	ids := make([]string, 0, len(s.used))
	for id := range s.used {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]Finding, 0, len(ids))
	for _, id := range ids {
		out = append(out, s.used[id])
	}
	return out
}

// Undeclared returns used services that are not in declared.
func (s *Scanner) Undeclared(declared []string) []Finding {
	d := NewSet(declared...)
	var out []Finding
	for _, f := range s.Used() {
		if !d.Has(f.Service) {
			out = append(out, f)
		}
	}
	return out
}

// UndeclaredError is returned when a bundle uses services its manifest does not declare.
type UndeclaredError struct{ Findings []Finding }

func (e *UndeclaredError) Error() string {
	parts := make([]string, 0, len(e.Findings))
	for _, f := range e.Findings {
		parts = append(parts, fmt.Sprintf("%s (%q in %s)", f.Service, f.Marker, f.File))
	}
	return "bundle uses services that are not declared in the manifest: " + strings.Join(parts, ", ")
}
