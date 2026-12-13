package racore

import (
	"context"
	"strings"
	"testing"
	"time"

	"rottenapple/devicekey"
)

func TestEvaluateLevelChecks(t *testing.T) {
	p := DefaultLevelPolicy
	l1 := LevelInputs{LicenseActive: true, IDVerified: true, TwoFactor: true, CertIssued: true, DeviceCount: 1}
	if lvl, _ := EvaluateLevelChecks(p, LevelInputs{}); lvl != 0 {
		t.Fatal(lvl)
	}
	if lvl, _ := EvaluateLevelChecks(p, l1); lvl != 1 {
		t.Fatal(lvl)
	}
	l2 := l1
	l2.ApprovedApps, l2.LicenseAgeDays, l2.Stats = 1, 30, LevelUsage{CrashFreePct: 99, AnalyticsSessions: 100}
	if lvl, _ := EvaluateLevelChecks(p, l2); lvl != 2 {
		t.Fatal(lvl)
	}
	l2.Stats.AnalyticsSessions = 99 // analytics sent back is required (SDK_LEVELS §2)
	if lvl, _ := EvaluateLevelChecks(p, l2); lvl != 1 {
		t.Fatal(lvl)
	}
	l3 := l2
	l3.Stats = LevelUsage{CrashFreePct: 99, AnalyticsSessions: 500, Installs: 1000, PayoutSetUp: true, AnalyticsOnLatest: true}
	l3.ApprovedApps, l3.LicenseAgeDays = 3, 90
	if lvl, _ := EvaluateLevelChecks(p, l3); lvl != 3 {
		t.Fatal(lvl)
	}
	l3.StrikeIn180Days = true
	if lvl, _ := EvaluateLevelChecks(p, l3); lvl != 2 {
		t.Fatal(lvl)
	}
	l3.StrikeIn180Days, l3.OpenStrikes = false, 1
	if lvl, _ := EvaluateLevelChecks(p, l3); lvl != 1 {
		t.Fatal(lvl)
	}
}

func TestProgressiveUnlockRaisesNeverLowers(t *testing.T) {
	usage := LevelUsage{CrashFreePct: 99.5, AnalyticsSessions: 250}
	c := newCatEnv(t, func(cfg *Config) {
		cfg.LevelStats = func(context.Context, int64) (LevelUsage, error) { return usage, nil }
	})
	tm, err := c.svc.Team(c.ctx, c.team.ID)
	c.must(err)
	tm.Level = 0 // fixtures start high; start from scratch
	c.must(c.svc.put(c.ctx, fStore, "Team", tm.ID, tm, nil))
	rep, err := c.svc.TeamLevelReport(c.ctx, tm.ID)
	c.must(err)
	if rep.Supported != 0 || !strings.Contains(strings.Join(rep.Missing, ";"), "developer license active") {
		t.Fatalf("%+v", rep)
	}
	// L1: license, approved certificate (which needs a verified ID), 2FA, a device
	c.svc.mu.Lock()
	c.must(c.svc.grantLocked(c.ctx, c.lead.ID, EntDevLicense, "test", c.clk.Now().UnixMilli(), 0))
	c.must(c.svc.put(c.ctx, fCerts, "CertRequest", 9001, &CertRequest{ID: 9001, Account: c.lead.ID, State: CertApproved}, nil))
	c.svc.mu.Unlock()
	k, err := devicekey.NewSoftware()
	if err != nil {
		t.Fatal(err)
	}
	c.register(k)
	// an approved app, then 31 days
	v := c.scanned(1)
	_, err = c.decide(v, "approve", "other")
	c.must(err)
	c.clk.Advance(31 * 24 * time.Hour)
	rep, up, err := c.svc.ApplyLevelRules(c.ctx, tm.ID)
	c.must(err)
	if rep.Supported != 2 || !up || rep.Current != 2 {
		t.Fatalf("%+v up=%v", rep, up)
	}
	// worse numbers later do not lower the level
	usage.CrashFreePct = 50
	rep, up, err = c.svc.ApplyLevelRules(c.ctx, tm.ID)
	c.must(err)
	if up || rep.Current != 2 || rep.Supported != 1 {
		t.Fatalf("%+v up=%v", rep, up)
	}
	n, err := c.svc.SweepLevels(c.ctx)
	c.must(err)
	if n != 0 {
		t.Fatal(n)
	}
}
