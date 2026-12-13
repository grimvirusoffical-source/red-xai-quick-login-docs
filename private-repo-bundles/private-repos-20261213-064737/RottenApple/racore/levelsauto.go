package racore

import (
	"context"
	"net/http"
	"time"
)

// Progressive unlock (docs/SDK_LEVELS.md §2), automatic: gathers the inputs ra-core has and applies the
// thresholds of levels.go's LevelPolicy: the store works out which level a team's record supports
// and raises the team to it. It never lowers a level and never grants L4 (manual approval per service).
// Downgrades stay explicit: a confirmed bypass resets the team to L1 (§3), and the owner can set any
// level (PUT /v1/teams/{id}/level).

// LevelUsage are the usage numbers the store does not keep itself (crash-free rate, analytics sessions,
// installs, payout). Config.LevelStats supplies them; without it those criteria count as not met.
type LevelUsage struct {
	CrashFreePct      float64 // over the shipped builds' sessions
	AnalyticsSessions int     // sessions sent back for the best shipped build
	Installs          int
	PayoutSetUp       bool
	AnalyticsOnLatest bool // analytics on for the latest build of every live app
}

// LevelCheck is one criterion and whether the team meets it.
type LevelCheck struct {
	Level int    `json:"level"`
	Name  string `json:"name"`
	Met   bool   `json:"met"`
}

// LevelReport is what the team has, what the rules support and what is missing for the next level.
type LevelReport struct {
	Team       int64        `json:"team"`
	Current    int          `json:"current"`
	Supported  int          `json:"supported"` // the highest rule level (1..3) all of whose checks are met
	Checks     []LevelCheck `json:"checks"`
	Missing    []string     `json:"missing"` // unmet checks of the next level
	StatsKnown bool         `json:"statsKnown"`
}

// LevelInputs is everything the rules look at. EvaluateLevel is pure so the rules are testable.
type LevelInputs struct {
	LicenseActive   bool
	LicenseAgeDays  int
	IDVerified      bool
	IDExempt        bool // store owner: exempt from the ID check (never counts as verified)
	TwoFactor       bool
	CertIssued      bool
	DeviceCount     int
	ApprovedApps    int
	OpenStrikes     int
	StrikeIn180Days bool
	Stats           LevelUsage
}

func idLabel(in LevelInputs) string {
	if in.IDExempt && !in.IDVerified {
		return "ID verified: exempt (store owner, no ID check made)"
	}
	return "ID verified"
}

func certLabel(in LevelInputs) string {
	if in.IDExempt && !in.CertIssued {
		return "certificate issued: not issued"
	}
	return "certificate issued"
}

// EvaluateLevelChecks applies the §2 table with the thresholds of p (DefaultLevelPolicy unless the owner
// changed them), plus the analytics criteria SDK_LEVELS added.
func EvaluateLevelChecks(p LevelPolicy, in LevelInputs) (int, []LevelCheck) {
	checks := []LevelCheck{
		{1, "developer license active", in.LicenseActive},
		{1, idLabel(in), in.IDVerified},
		{1, "developer two-factor set up", in.TwoFactor},
		{1, certLabel(in), in.CertIssued},
		{1, "an upload device registered", in.DeviceCount > 0},
		{2, "at least " + itoa(int64(p.L2Apps)) + " approved app(s)", in.ApprovedApps >= p.L2Apps},
		{2, "license at least " + itoa(int64(p.L2Days)) + " days old", in.LicenseActive && in.LicenseAgeDays >= p.L2Days},
		{2, "no open strikes", in.OpenStrikes == 0},
		{2, "crash-free sessions at least 98 %", in.Stats.CrashFreePct >= p.L2CrashFree},
		{2, "analytics sent back for a shipped build (at least 100 sessions)", in.Stats.AnalyticsSessions >= 100},
		{3, "at least " + itoa(int64(p.L3Apps)) + " approved apps", in.ApprovedApps >= p.L3Apps},
		{3, "license at least " + itoa(int64(p.L3Days)) + " days old", in.LicenseActive && in.LicenseAgeDays >= p.L3Days},
		{3, "at least " + itoa(int64(p.L3Installs)) + " installs", in.Stats.Installs >= p.L3Installs},
		{3, "no strike in " + itoa(int64(p.L3StrikeFreeDays)) + " days", !in.StrikeIn180Days},
		{3, "payout set up", in.Stats.PayoutSetUp},
		{3, "analytics on for the latest build of each live app", in.Stats.AnalyticsOnLatest},
	}
	level := 0
	for l := 1; l <= 3; l++ {
		for _, c := range checks {
			if c.Level == l && !c.Met {
				return level, checks
			}
		}
		level = l
	}
	return level, checks
}

// TeamLevelReport gathers the inputs for a team (its owner's license, ID, 2FA and certificate; the
// team's devices, apps and strikes) and evaluates them.
func (s *Service) TeamLevelReport(ctx context.Context, teamID int64) (*LevelReport, error) {
	s.mu.Lock()
	in, cur, err := s.levelInputsLocked(ctx, teamID)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	known := false
	if s.cfg.LevelStats != nil {
		st, err := s.cfg.LevelStats(ctx, teamID)
		if err != nil {
			return nil, err
		}
		in.Stats, known = st, true
	}
	lvl, checks := EvaluateLevelChecks(DefaultLevelPolicy, in)
	r := &LevelReport{Team: teamID, Current: cur, Supported: lvl, Checks: checks, Missing: []string{}, StatsKnown: known}
	next := lvl + 1
	if cur >= next {
		next = cur + 1
	}
	for _, c := range checks {
		if c.Level == next && !c.Met {
			r.Missing = append(r.Missing, c.Name)
		}
	}
	return r, nil
}

func (s *Service) levelInputsLocked(ctx context.Context, teamID int64) (LevelInputs, int, error) {
	var in LevelInputs
	t, err := s.Team(ctx, teamID)
	if err != nil {
		return in, 0, err
	}
	owner, err := s.loadAccount(ctx, t.OwnerAccount)
	if err != nil {
		return in, 0, err
	}
	now := s.nowMs()
	in.TwoFactor = owner.Totp
	ents, err := s.entitlementsLocked(ctx, owner.ID)
	if err != nil {
		return in, 0, err
	}
	for _, e := range ents {
		if e.Key == EntDevLicense && e.RevokedMs == 0 && (e.EndsMs == 0 || e.EndsMs > now) {
			in.LicenseActive = true
			if d := int((now - e.StartMs) / int64(24*time.Hour/time.Millisecond)); d > in.LicenseAgeDays {
				in.LicenseAgeDays = d
			}
		}
	}
	certs, err := s.certsLocked(ctx)
	if err != nil {
		return in, 0, err
	}
	for _, c := range certs {
		if c.Account == owner.ID && c.State == CertApproved {
			if c.IDStatus == IDStatusExempt { // QA M4: the owner's exemption verifies nothing and issues nothing
				in.IDExempt = true
				continue
			}
			in.CertIssued, in.IDVerified = true, true // approval needs a verified, adult, name-matching ID
		}
	}
	devs, err := s.devicesLocked(ctx, t.ID)
	if err != nil {
		return in, 0, err
	}
	for _, d := range devs {
		if d.RevokedMs == 0 {
			in.DeviceCount++
		}
	}
	apps, err := s.allApps(ctx)
	if err != nil {
		return in, 0, err
	}
	for _, a := range apps {
		if a.Team == t.ID && a.LiveVersion != 0 {
			in.ApprovedApps++
		}
	}
	strikes, err := s.allStrikesLocked(ctx)
	if err != nil {
		return in, 0, err
	}
	members := map[int64]bool{owner.ID: true}
	for _, st := range t.Seats {
		if st.Account != 0 {
			members[st.Account] = true
		}
	}
	cut := now - int64(DefaultLevelPolicy.L3StrikeFreeDays)*(24*time.Hour).Milliseconds()
	for _, st := range strikes {
		if !members[st.Account] {
			continue
		}
		if !st.Cleared && st.ExpiresMs > now {
			in.OpenStrikes++
		}
		if st.CreatedMs > cut && !st.Cleared {
			in.StrikeIn180Days = true
		}
	}
	return in, t.Level, nil
}

// ApplyLevelRules raises the team to the level its record supports (never down, never to L4).
func (s *Service) ApplyLevelRules(ctx context.Context, teamID int64) (*LevelReport, bool, error) {
	r, err := s.TeamLevelReport(ctx, teamID)
	if err != nil {
		return nil, false, err
	}
	if r.Supported <= r.Current {
		return r, false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.Team(ctx, teamID)
	if err != nil {
		return nil, false, err
	}
	if t.Level >= r.Supported { // changed meanwhile
		return r, false, nil
	}
	from := t.Level
	t.Level = r.Supported
	if err := s.put(ctx, fStore, "Team", t.ID, t, nil); err != nil {
		return nil, false, err
	}
	r.Current = t.Level
	return r, true, s.audit(ctx, 0, "team.level.auto", "team:"+itoa(t.ID), 0, "level "+itoa(int64(from))+" -> "+itoa(int64(t.Level)))
}

// SweepLevels applies the rules to every team; returns how many were raised.
func (s *Service) SweepLevels(ctx context.Context) (int, error) {
	recs, err := s.st.List(ctx, fStore, "Team")
	if err != nil {
		return 0, err
	}
	n := 0
	for _, rec := range recs {
		_, up, err := s.ApplyLevelRules(ctx, rec.ID)
		if err != nil {
			return n, err
		}
		if up {
			n++
		}
	}
	return n, nil
}

func (s *Service) levelRoutes(prin func(string, string, apiHandler)) {
	// a developer sees their team's level and what the next one needs; asking re-applies the rules
	prin("GET /v1/dev/level", "store.read", func(w http.ResponseWriter, r *http.Request) error {
		acct := princOf(r).acct
		s.mu.Lock()
		t, err := s.teamOfLocked(r.Context(), acct.ID)
		s.mu.Unlock()
		if err != nil {
			return err
		}
		if t == nil {
			return aerr(404, "no_team", "you are not on a developer team")
		}
		rep, _, err := s.ApplyLevelRules(r.Context(), t.ID)
		if err != nil {
			return err
		}
		writeJSON(w, 200, rep)
		return nil
	})
}
