package racore

import (
	"encoding/json"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// ANALYTICS RECEIVER - STUB. SPEC §18 describes the launcher's analytics; the launcher checks events on the
// person's computer. This is the other end, and it is a STUB:
//
//   * it is off unless ra-core runs with --analytics-stub (Config.AnalyticsStub);
//   * it re-checks every event (a client is never trusted), keeps only counters in MEMORY, and forgets them
//     on restart: nothing is written to disk and nothing is sent anywhere;
//   * a cut is shown only when at least MinCohort different installs contributed (k-anonymity);
//   * there is no developer dashboard, no retention policy and no "delete my analytics data" server call.
//
// The real receiver (storage, retention, deletion, a developer dashboard) is not built.

// MinCohort is the smallest number of distinct installs a reported number may rest on.
const MinCohort = 5

var (
	anEventRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	anPropRe  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,29}$`)
	anValRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,31}$`)
	anAppRe   = regexp.MustCompile(`^[a-z0-9]+(\.[a-z0-9-]+)+$`)
	anIDRe    = regexp.MustCompile(`^[a-f0-9]{24}$`)
	anDigits  = regexp.MustCompile(`[0-9]{7,}`)
)

type anEvent struct {
	App     string                 `json:"app"`
	Name    string                 `json:"name"`
	Props   map[string]interface{} `json:"props"`
	TimeMs  int64                  `json:"timeMs"`
	Install string                 `json:"install"`
	Session string                 `json:"session"`
}

type anCounts struct {
	events   int
	installs map[string]struct{}
}

type analyticsStub struct {
	mu   sync.Mutex
	cuts map[string]*anCounts // "app\x00name"
	max  int
}

func newAnalyticsStub() *analyticsStub {
	return &analyticsStub{cuts: map[string]*anCounts{}, max: 5000}
}

func anLooksLikePII(s string) bool {
	return strings.ContainsAny(s, "@/\\") || anDigits.MatchString(s) || strings.Contains(s, "://")
}

func (e *anEvent) valid() bool {
	if !anAppRe.MatchString(e.App) || len(e.App) > 100 || !anEventRe.MatchString(e.Name) || !anIDRe.MatchString(e.Install) {
		return false
	}
	if len(e.Props) > 20 {
		return false
	}
	for k, v := range e.Props {
		if !anPropRe.MatchString(k) {
			return false
		}
		switch x := v.(type) {
		case bool:
		case float64:
			if x != x || x > 1e12 || x < -1e12 {
				return false
			}
		case string:
			if !anValRe.MatchString(x) || anLooksLikePII(x) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (a *analyticsStub) add(evs []anEvent) (accepted, rejected int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range evs {
		e := &evs[i]
		if !e.valid() {
			rejected++
			continue
		}
		k := e.App + "\x00" + e.Name
		c := a.cuts[k]
		if c == nil {
			if len(a.cuts) >= a.max { // bounded memory: refuse new cuts, keep the old ones
				rejected++
				continue
			}
			c = &anCounts{installs: map[string]struct{}{}}
			a.cuts[k] = c
		}
		c.events++
		if len(c.installs) < 100000 {
			c.installs[e.Install] = struct{}{}
		}
		accepted++
	}
	return
}

// AnalyticsRow is one reported cut.
type AnalyticsRow struct {
	App      string `json:"app"`
	Event    string `json:"event"`
	Events   int    `json:"events"`
	Installs int    `json:"installs"`
}

// summary applies the k-anonymity floor: rows resting on fewer than MinCohort installs are counted, not shown.
func (a *analyticsStub) summary() (rows []AnalyticsRow, hidden int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for k, c := range a.cuts {
		if len(c.installs) < MinCohort {
			hidden++
			continue
		}
		p := strings.SplitN(k, "\x00", 2)
		rows = append(rows, AnalyticsRow{App: p[0], Event: p[1], Events: c.events, Installs: len(c.installs)})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].App != rows[j].App {
			return rows[i].App < rows[j].App
		}
		return rows[i].Event < rows[j].Event
	})
	return
}

func (s *Service) analyticsRoutes(pub func(string, apiHandler)) {
	pub("POST /v1/analytics/events", func(w http.ResponseWriter, r *http.Request) error {
		w.Header().Set("X-RA-Stub", "analytics")
		if s.analytics == nil {
			return aerr(501, "analytics_off", "this store does not collect usage statistics (analytics receiver is a stub and is off)")
		}
		ip := s.HashIP(s.clientIP(r))
		if s.events.count("analytics-ip:"+ip, 60e9) >= 30 {
			return aerr(429, "slow_down", "too many uploads")
		}
		s.events.add("analytics-ip:" + ip)
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		var in struct {
			Events []anEvent `json:"events"`
		}
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil || len(in.Events) == 0 || len(in.Events) > 200 {
			return aerr(400, "bad_batch", "send 1 to 200 events")
		}
		acc, rej := s.analytics.add(in.Events)
		writeJSON(w, 200, map[string]interface{}{"accepted": acc, "rejected": rej, "stub": true})
		return nil
	})
}
