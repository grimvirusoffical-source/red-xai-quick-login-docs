package racore

import "testing"

func TestEvaluateLevel(t *testing.T) {
	p := DefaultLevelPolicy
	base := LevelStats{Licensed: true, CertIssued: true, MacRegistered: true}
	l2 := base
	l2.ApprovedApps, l2.DaysAsDev, l2.CrashFreePct, l2.DaysSinceLastStrike = 1, 30, 98, 9999
	l3 := l2
	l3.ApprovedApps, l3.DaysAsDev, l3.Installs, l3.DaysSinceLastStrike, l3.PayoutSetup = 3, 90, 1000, 180, true

	mut := func(s LevelStats, f func(*LevelStats)) LevelStats { f(&s); return s }
	cases := []struct {
		name string
		s    LevelStats
		want int
	}{
		{"nothing", LevelStats{}, 0},
		{"no license", mut(base, func(s *LevelStats) { s.Licensed = false }), 0},
		{"no cert", mut(base, func(s *LevelStats) { s.CertIssued = false }), 0},
		{"no mac", mut(base, func(s *LevelStats) { s.MacRegistered = false }), 0},
		{"starter", base, 1},
		{"l2 exact", l2, 2},
		{"l2 29 days", mut(l2, func(s *LevelStats) { s.DaysAsDev = 29 }), 1},
		{"l2 no app", mut(l2, func(s *LevelStats) { s.ApprovedApps = 0 }), 1},
		{"l2 crashy", mut(l2, func(s *LevelStats) { s.CrashFreePct = 97.9 }), 1},
		{"l2 open strike", mut(l2, func(s *LevelStats) { s.OpenStrikes = true }), 1},
		{"l3 exact", l3, 3},
		{"l3 2 apps", mut(l3, func(s *LevelStats) { s.ApprovedApps = 2 }), 2},
		{"l3 89 days", mut(l3, func(s *LevelStats) { s.DaysAsDev = 89 }), 2},
		{"l3 999 installs", mut(l3, func(s *LevelStats) { s.Installs = 999 }), 2},
		{"l3 strike 179d ago", mut(l3, func(s *LevelStats) { s.DaysSinceLastStrike = 179 }), 2},
		{"l3 no payout", mut(l3, func(s *LevelStats) { s.PayoutSetup = false }), 2},
		{"l3 open strike", mut(l3, func(s *LevelStats) { s.OpenStrikes = true }), 1},
		{"l3 but lost license", mut(l3, func(s *LevelStats) { s.Licensed = false }), 0},
	}
	for _, c := range cases {
		if got := p.EvaluateLevel(c.s); got != c.want {
			t.Errorf("%s: got L%d want L%d", c.name, got, c.want)
		}
	}
}
