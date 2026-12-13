package racore

// LevelStats are the inputs of the proposed unlock-level rules (SPEC §9.2). ra-core does not
// collect most of them yet (installs, crash rates, payouts live in later phases), so the caller
// supplies them; the rules themselves are implemented and tested.
type LevelStats struct {
	Licensed, CertIssued, MacRegistered bool
	ApprovedApps                        int
	DaysAsDev                           int
	CrashFreePct                        float64 // first app's crash-free session rate
	Installs                            int
	OpenStrikes                         bool
	DaysSinceLastStrike                 int // large number when there was never a strike
	PayoutSetup                         bool
}

// LevelPolicy holds the proposal thresholds; the owner edits them in the owner console (D-decision).
type LevelPolicy struct {
	L2Apps, L2Days   int
	L2CrashFree      float64
	L3Apps, L3Days   int
	L3Installs       int
	L3StrikeFreeDays int
}

// DefaultLevelPolicy is the SPEC §9.2 proposal. These numbers are proposals, not decisions.
var DefaultLevelPolicy = LevelPolicy{L2Apps: 1, L2Days: 30, L2CrashFree: 98, L3Apps: 3, L3Days: 90, L3Installs: 1000, L3StrikeFreeDays: 180}

// EvaluateLevel returns the highest automatic level (0..3) the stats earn. Level 4 is never
// automatic. Levels are cumulative: failing L1 means L0 whatever else is true.
func (p LevelPolicy) EvaluateLevel(s LevelStats) int {
	if !(s.Licensed && s.CertIssued && s.MacRegistered) {
		return 0
	}
	if !(s.ApprovedApps >= p.L2Apps && s.DaysAsDev >= p.L2Days && !s.OpenStrikes && s.CrashFreePct >= p.L2CrashFree) {
		return 1
	}
	if !(s.ApprovedApps >= p.L3Apps && s.DaysAsDev >= p.L3Days && s.Installs >= p.L3Installs &&
		!s.OpenStrikes && s.DaysSinceLastStrike >= p.L3StrikeFreeDays && s.PayoutSetup) {
		return 2
	}
	return 3
}
