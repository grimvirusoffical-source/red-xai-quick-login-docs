package racore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"rottenapple/scan"
)

// The scan hookup: a version in `submitted` is scanned by Config.Scan, and the aggregate result
// moves it to in_review (clean, or a human is needed) or rejected (a high-severity finding).
// This is a pre-scan, not antivirus (see package scan). A human still decides every approval.

const (
	maxScanAttempts = 3
	staleScanAfter  = 15 * time.Minute
)

// ErrNoScanner is returned when no scan pipeline is configured; versions then stay `submitted`
// rather than being waved through.
func errNoScanner() error {
	return aerr(503, "scanner_not_configured", "no scan pipeline is configured, so versions wait in `submitted`")
}

// ScanVersion scans one version. It is safe to call twice: only a `submitted` version (or a
// `scanning` one that has been stuck longer than 15 minutes, e.g. after a crash) is scanned.
func (s *Service) ScanVersion(ctx context.Context, versionID int64) (*AppVersion, error) {
	if s.cfg.Scan == nil || len(s.cfg.Scan.Scanners) == 0 {
		return nil, errNoScanner()
	}
	// 1. claim the version
	s.mu.Lock()
	v, err := s.loadVersion(ctx, versionID)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	stale := v.State == VScanning && s.nowMs()-v.ScanStartedMs > staleScanAfter.Milliseconds()
	if v.State != VSubmitted && !stale {
		s.mu.Unlock()
		return nil, aerr(409, "bad_transition", "this version is %s, so it cannot be scanned now", v.State)
	}
	if stale { // reclaim: scanning -> submitted -> scanning, with both events recorded
		if err := s.transitionLocked(ctx, v, VSubmitted, 0, "the earlier scan did not finish; trying again"); err != nil {
			s.mu.Unlock()
			return nil, err
		}
	}
	started := s.nowMs()
	v.ScanStartedMs, v.ScanAttempts = started, v.ScanAttempts+1
	if err := s.transitionLocked(ctx, v, VScanning, 0, fmt.Sprintf("scan started (attempt %d)", v.ScanAttempts)); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	build, err := s.getBuild(ctx, v.Build)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}

	// 2. scan outside the lock
	var res *scan.Result
	var scanErr error
	if build == nil {
		scanErr = fmt.Errorf("the build record is missing")
	} else {
		res, scanErr = s.scanBuild(ctx, build)
	}

	// 3. apply the result, unless the version was withdrawn or reclaimed meanwhile
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.loadVersion(ctx, versionID)
	if err != nil {
		return nil, err
	}
	if cur.State != VScanning || cur.ScanStartedMs != started {
		return cur, nil
	}
	if scanErr != nil {
		s.cfg.Logf("scan of version %d failed: %v", versionID, scanErr)
		if cur.ScanAttempts < maxScanAttempts {
			if err := s.transitionLocked(ctx, cur, VSubmitted, 0, "the scan could not run; it will be retried"); err != nil {
				return nil, err
			}
			return cur, nil
		}
		cur.ScanVerdict = "incomplete"
		cur.InReviewMs = s.nowMs()
		if cur.FastReview {
			cur.SLADueMs = s.fastDue(time.UnixMilli(cur.InReviewMs), cur.Expedited)
		}
		if err := s.transitionLocked(ctx, cur, VInReview, 0, "the scan could not run after 3 attempts; a human must look at this build by hand"); err != nil {
			return nil, err
		}
		return cur, nil
	}
	if err := s.storeScan(ctx, cur, res, started); err != nil {
		return nil, err
	}
	cur.ScanVerdict = string(res.Verdict)
	cur.ScanHigh, cur.ScanMedium, cur.ScanLow = res.High, res.Medium, res.Low
	if res.Verdict == scan.VerdictBlock {
		cur.DecidedMs, cur.DecidedBy, cur.DecisionCode = s.nowMs(), 0, "scan_blocked"
		cur.DecisionReason = summarize(res)
		if err := s.transitionLocked(ctx, cur, VRejected, 0, "scan_blocked: "+cur.DecisionReason); err != nil {
			return nil, err
		}
		if malwareish(res) {
			if build != nil {
				s.signalMalwareLocked(ctx, build.Account, cur.AppIDForLog())
			}
			if app, err := s.loadApp(ctx, cur.App); err == nil {
				app.PolicyRejections++
				if err := s.putApp(ctx, app); err != nil {
					s.cfg.Logf("policy counter not updated: %v", err)
				}
			}
		}
		return cur, nil
	}
	cur.InReviewMs = s.nowMs()
	if cur.FastReview {
		cur.SLADueMs = s.fastDue(time.UnixMilli(cur.InReviewMs), cur.Expedited)
	}
	reason := "scan " + string(res.Verdict) + "; waiting for a human reviewer"
	if res.Incomplete {
		reason += " (a scanner failed: " + strings.Join(res.Failed(), ", ") + ")"
	}
	if err := s.transitionLocked(ctx, cur, VInReview, 0, reason); err != nil {
		return nil, err
	}
	return cur, nil
}

// malwareish: a high finding from a scanner other than the service-usage check (an undeclared
// service is a mistake or a policy matter, not evidence of malware).
func malwareish(r *scan.Result) bool {
	for _, f := range r.Findings {
		if f.Severity == scan.High && f.Scanner != "service-usage" {
			return true
		}
	}
	return false
}

func summarize(r *scan.Result) string {
	var parts []string
	for _, f := range r.Findings {
		if f.Severity != scan.High {
			continue
		}
		p := f.Code
		if f.Path != "" {
			p += " in " + f.Path
		}
		parts = append(parts, p)
		if len(parts) == 5 {
			break
		}
	}
	return fmt.Sprintf("%d high-severity finding(s): %s", r.High, strings.Join(parts, "; "))
}

func (s *Service) scanBuild(ctx context.Context, b *Build) (*scan.Result, error) {
	rc, err := s.st.PackGet(ctx, packBuilds, b.PackName)
	if err != nil {
		return nil, fmt.Errorf("opening the stored build: %w", err)
	}
	defer rc.Close()
	dir := s.cfg.StagingDir
	if dir == "" {
		dir = os.TempDir()
	}
	f, err := os.CreateTemp(dir, ".scan-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), rc)
	if err != nil {
		return nil, fmt.Errorf("reading the stored build: %w", err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != b.FileSHA256 || n != b.Size {
		return nil, fmt.Errorf("the stored build does not match its recorded hash")
	}
	t, err := scan.LoadTarget(f, n, scan.LoadOptions{})
	if err != nil {
		return nil, err
	}
	return s.cfg.Scan.Run(ctx, t), nil
}

func (s *Service) storeScan(ctx context.Context, v *AppVersion, res *scan.Result, started int64) error {
	run := &ScanRun{ID: v.ID, Verdict: string(res.Verdict), Truncated: res.Truncated, StartedMs: started, DoneMs: s.nowMs(),
		Disclaimer: res.Disclaimer, Failed: nz(res.Failed()), Scanners: []string{}}
	for _, r := range res.Runs {
		run.Scanners = append(run.Scanners, r.Name)
	}
	for i, f := range res.Findings {
		msg := f.Message
		if len(msg) > 300 {
			msg = msg[:300]
		}
		run.Findings = append(run.Findings, ScanFinding{ID: int64(i + 1), Scanner: f.Scanner, Severity: string(f.Severity), Code: f.Code, Path: f.Path, Message: msg})
	}
	return s.put(ctx, fCatalog, "ScanRun", v.ID, run, nil)
}

// RunPendingScans scans every submitted version (and any scan stuck for more than 15 minutes). It
// returns how many versions it processed. ra-core calls it on a timer.
func (s *Service) RunPendingScans(ctx context.Context) (int, error) {
	if s.cfg.Scan == nil || len(s.cfg.Scan.Scanners) == 0 {
		return 0, errNoScanner()
	}
	s.mu.Lock()
	all, err := s.versionsOfLocked(ctx, 0)
	s.mu.Unlock()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, v := range all {
		stale := v.State == VScanning && s.nowMs()-v.ScanStartedMs > staleScanAfter.Milliseconds()
		if v.State != VSubmitted && !stale {
			continue
		}
		if _, err := s.ScanVersion(ctx, v.ID); err != nil {
			s.cfg.Logf("scanning version %d: %v", v.ID, err)
			continue
		}
		n++
	}
	return n, nil
}
