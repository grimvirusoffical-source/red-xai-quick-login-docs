package testhours

import "fmt"

// Review paths a developer may take for one build.
const (
	PathMega     = "mega"     // Mega licence: straight to review, 3-day decision
	PathPaid     = "paid"     // $10 paid review, 3-day decision, skips the 15 hours
	PathTestData = "testdata" // free: 15 hours of test data first
	PathStaff    = "staff"    // admins and owners: exempt
)

// PathOption is one choice shown in the submit flow.
type PathOption struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Available  bool   `json:"available"`
	Reason     string `json:"reason,omitempty"`
	PriceCents int64  `json:"priceCents"`
	SLADays    int    `json:"slaDays,omitempty"`
	FakeMoney  bool   `json:"fakeMoney,omitempty"`
}

// Policy is what the submit flow shows: from the store's review-eligibility for a build, or derived
// from roles and entitlements when there is no build yet (or the store is older).
type Policy struct {
	Tier            string       `json:"tier"` // mega | regular | staff
	RequiredSeconds int64        `json:"requiredTestSeconds"`
	Paths           []PathOption `json:"paths"`
	Splash          struct {
		Custom bool `json:"custom"`
		Skip   bool `json:"skip"`
	} `json:"splash"`
	Source   string    `json:"source"` // store | derived
	Progress *Progress `json:"progress,omitempty"`
}

// FromEligibility turns ra-core's review-eligibility answer for a build into the submit choices.
// roles/ents only decide the splash rights (the store answers the rest).
func FromEligibility(e Eligibility, fakeMoney bool) Policy {
	p := Policy{Tier: "regular", RequiredSeconds: e.RequiredMs / 1000, Source: "store"}
	pr := e.Progress()
	p.Progress = &pr
	switch {
	case e.Staff:
		p.Tier = "staff"
	case e.Mega:
		p.Tier = "mega"
	}
	p.Splash.Custom, p.Splash.Skip = p.Tier != "regular", p.Tier != "regular"
	sla := e.SLAHours / 24
	if sla == 0 {
		sla = 3
	}
	if p.Tier == "staff" {
		p.Paths = []PathOption{{ID: PathStaff, Label: "Staff: exempt, straight to review", Available: true}}
		return p
	}
	if e.Mega {
		p.Paths = append(p.Paths, PathOption{ID: PathMega, Label: fmt.Sprintf("Mega: send straight to review (decision within %d days, included)", sla), Available: true, SLADays: sla})
		return p
	}
	p.Paths = append(p.Paths, PathOption{ID: PathMega, Label: "Mega: send straight to review", Reason: "needs the Mega developer licence ($100/year)", SLADays: sla})
	paid := PathOption{ID: PathPaid, Label: fmt.Sprintf("Pay $%d for a %d-day review (skips the test hours)", e.PaidReviewCents/100, sla), PriceCents: int64(e.PaidReviewCents),
		SLADays: sla, FakeMoney: fakeMoney, Reason: "needs a signed-in session with a fresh two-factor code"}
	paid.Available = has(e.Options, "paid_review")
	p.Paths = append(p.Paths, paid)
	td := PathOption{ID: PathTestData, Label: fmt.Sprintf("Free: wait for %.0f test hours", e.Required)}
	if e.Path == "test_hours" {
		td.Available = true
	} else {
		td.Reason = fmt.Sprintf("not ready yet: %s of %.0f hours recorded by %d account(s)", fmtHours(pr.Hours()), e.Required, e.Accounts)
	}
	p.Paths = append(p.Paths, td)
	return p
}

func has(l []string, v string) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

// Derive computes the policy from roles and entitlements (no build yet, or an older store).
// paidReviewCents comes from the price book (review.paid); 0 means $10.
func Derive(roles []string, entitlements []string, progress *Progress, paidReviewCents int64, fakeMoney bool) Policy {
	if paidReviewCents == 0 {
		paidReviewCents = 1000
	}
	p := Policy{Tier: "regular", RequiredSeconds: RequiredSeconds, Source: "derived"}
	switch {
	case has(roles, "owner") || has(roles, "admin"):
		p.Tier = "staff"
	case has(entitlements, "dev:mega"):
		p.Tier = "mega"
	}
	p.Splash.Custom = p.Tier != "regular"
	p.Splash.Skip = p.Tier != "regular"
	if p.Tier == "staff" {
		p.Paths = []PathOption{{ID: PathStaff, Label: "Staff: exempt, straight to review", Available: true}}
		return p
	}
	if p.Tier == "mega" {
		p.Paths = append(p.Paths, PathOption{ID: PathMega, Label: "Mega: send straight to review (decision within 3 days)", Available: true, SLADays: 3})
	} else {
		p.Paths = append(p.Paths, PathOption{ID: PathMega, Label: "Mega: send straight to review", Available: false, Reason: "needs the Mega developer licence ($100/year)", SLADays: 3})
	}
	p.Paths = append(p.Paths, PathOption{ID: PathPaid, Label: "Pay for a 3-day review", Available: true, PriceCents: paidReviewCents, SLADays: 3, FakeMoney: fakeMoney,
		Reason: "needs a signed-in session with a fresh two-factor code"})
	td := PathOption{ID: PathTestData, Label: "Free: collect 15 hours of test data first", PriceCents: 0}
	if progress != nil && progress.Ready {
		td.Available = true
	} else {
		have := 0.0
		if progress != nil {
			have = progress.Hours()
		}
		td.Reason = "not ready yet: " + fmtHours(have) + " of 15 hours collected"
	}
	if p.Tier == "mega" {
		td.Reason = "not needed with Mega"
	}
	p.Paths = append(p.Paths, td)
	return p
}

func fmtHours(h float64) string {
	b := []byte{}
	whole := int(h)
	frac := int((h-float64(whole))*10 + 0.5)
	if frac == 10 {
		whole++
		frac = 0
	}
	b = append(b, []byte(itoa(whole))...)
	b = append(b, '.', byte('0'+frac))
	return string(b)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for n > 0 {
		s = string(rune('0'+n%10)) + s
		n /= 10
	}
	return s
}
