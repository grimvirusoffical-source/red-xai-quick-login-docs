// Package scan is the malware PRE-scan pipeline interface (SPEC §13.2) and three small scanners.
//
// Be clear about what this is. It is NOT an antivirus. It has no signature database (the hash
// deny-list ships empty), it does not execute anything, it cannot see inside compressed or
// encrypted payloads, and the string/entropy rules are rules of thumb that an author who tests
// against them will evade. What it does give you: a pluggable place to run scanners (a real ClamAV,
// YARA or sandbox adapter would implement Scanner), a result format with severities, and an
// aggregate that fails closed: a scanner that errors can never produce a "clean" verdict, and a
// high-severity finding blocks.
//
// The aggregate feeds the review state machine in racore (scanning -> in_review | rejected).
package scan

import (
	"context"
	"fmt"
	"sort"
	"time"
)

// Severity of a finding.
type Severity string

const (
	Info   Severity = "info"
	Low    Severity = "low"
	Medium Severity = "medium"
	High   Severity = "high"
)

func (s Severity) rank() int {
	switch s {
	case High:
		return 3
	case Medium:
		return 2
	case Low:
		return 1
	}
	return 0
}

// Valid reports whether s is one of the four severities.
func (s Severity) Valid() bool { return s == Info || s == Low || s == Medium || s == High }

// Finding is one thing a scanner noticed.
type Finding struct {
	Scanner  string   `json:"scanner"`
	Code     string   `json:"code"`
	Severity Severity `json:"severity"`
	Path     string   `json:"path"` // payload path, or "" for the whole package
	Message  string   `json:"message"`
}

// Scanner inspects a Target. Implementations must be safe for concurrent use and must not execute
// or load anything from the target. They should return findings, not errors, for anything wrong
// with the target; an error means "the scanner itself could not run" and makes the verdict
// at best needs_review.
type Scanner interface {
	Name() string
	Scan(ctx context.Context, t *Target) ([]Finding, error)
}

// Verdict is the aggregate decision.
type Verdict string

const (
	// VerdictClean means none of the scanners that ran found anything of medium or high severity.
	// It does not mean the package is safe.
	VerdictClean Verdict = "clean"
	// VerdictNeedsReview means a human must look: a medium finding, or a scanner failed to run.
	VerdictNeedsReview Verdict = "needs_review"
	// VerdictBlock means at least one high-severity finding.
	VerdictBlock Verdict = "block"
)

// Disclaimer travels with every result.
const Disclaimer = "Heuristic pre-scan only. This is not antivirus: it does not detect new or obfuscated malware, and \"clean\" means only that these scanners found nothing."

// MaxFindings caps the stored findings; the counts stay exact.
const MaxFindings = 500

// ScannerRun is what happened to one scanner.
type ScannerRun struct {
	Name     string        `json:"name"`
	Findings int           `json:"findings"`
	Err      string        `json:"err,omitempty"`
	Took     time.Duration `json:"took"`
}

// Result is the aggregate of a pipeline run.
type Result struct {
	Verdict    Verdict      `json:"verdict"`
	Findings   []Finding    `json:"findings"` // sorted: high first; at most MaxFindings
	High       int          `json:"high"`
	Medium     int          `json:"medium"`
	Low        int          `json:"low"`
	Info       int          `json:"info"`
	Runs       []ScannerRun `json:"runs"`
	Incomplete bool         `json:"incomplete"` // a scanner failed, or no scanner was configured
	Truncated  bool         `json:"truncated"`  // some file contents were only partly scanned
	Dropped    int          `json:"dropped"`    // findings beyond MaxFindings (counted, not kept)
	Disclaimer string       `json:"disclaimer"`
}

// Failed names the scanners that errored.
func (r *Result) Failed() []string {
	var out []string
	for _, s := range r.Runs {
		if s.Err != "" {
			out = append(out, s.Name)
		}
	}
	return out
}

// Pipeline runs scanners in order over one target.
type Pipeline struct {
	Scanners []Scanner
}

// Run scans t. It never panics because of a scanner: a panic or error is recorded and the result
// is marked Incomplete. With no scanners the verdict is needs_review, never clean.
func (p *Pipeline) Run(ctx context.Context, t *Target) *Result {
	res := &Result{Disclaimer: Disclaimer, Truncated: t.AnyTruncated()}
	if p == nil || len(p.Scanners) == 0 {
		res.Incomplete = true
		res.Verdict = VerdictNeedsReview
		return res
	}
	var all []Finding
	for _, sc := range p.Scanners {
		run := ScannerRun{Name: sc.Name()}
		start := time.Now()
		fs, err := runOne(ctx, sc, t)
		run.Took = time.Since(start)
		if err != nil {
			run.Err = err.Error()
			res.Incomplete = true
		}
		for i := range fs {
			if fs[i].Scanner == "" {
				fs[i].Scanner = sc.Name()
			}
			if !fs[i].Severity.Valid() { // a buggy scanner cannot hide behind an unknown severity
				fs[i].Severity = Medium
			}
		}
		run.Findings = len(fs)
		res.Runs = append(res.Runs, run)
		all = append(all, fs...)
	}
	for _, f := range all {
		switch f.Severity {
		case High:
			res.High++
		case Medium:
			res.Medium++
		case Low:
			res.Low++
		default:
			res.Info++
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Severity.rank() != all[j].Severity.rank() {
			return all[i].Severity.rank() > all[j].Severity.rank()
		}
		if all[i].Scanner != all[j].Scanner {
			return all[i].Scanner < all[j].Scanner
		}
		if all[i].Code != all[j].Code {
			return all[i].Code < all[j].Code
		}
		return all[i].Path < all[j].Path
	})
	if len(all) > MaxFindings {
		res.Dropped = len(all) - MaxFindings
		all = all[:MaxFindings]
	}
	res.Findings = all
	switch {
	case res.High > 0:
		res.Verdict = VerdictBlock
	case res.Medium > 0 || res.Incomplete:
		res.Verdict = VerdictNeedsReview
	default:
		res.Verdict = VerdictClean
	}
	return res
}

func runOne(ctx context.Context, sc Scanner, t *Target) (fs []Finding, err error) {
	defer func() {
		if v := recover(); v != nil {
			fs, err = nil, fmt.Errorf("scanner panicked: %v", v)
		}
	}()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return sc.Scan(ctx, t)
}

// DefaultPipeline is the three built-in scanners. deny may be nil (an empty deny-list).
func DefaultPipeline(deny *HashDeny) *Pipeline {
	if deny == nil {
		deny = NewHashDeny()
	}
	return &Pipeline{Scanners: []Scanner{StaticScanner{}, deny, ServiceUsageScanner{}}}
}
