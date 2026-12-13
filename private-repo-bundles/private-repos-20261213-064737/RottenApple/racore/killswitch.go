package racore

import (
	"context"
	"net/http"
	"strings"
)

// Kill switches (SPEC §4.1 "System"): the owner turns off uploads, sign-ups, payments, ads or music with one
// click, for example while an incident is investigated. A switch refuses NEW actions with 503 "paused";
// nothing already done is undone (refunds, captures of approved ads and reading existing data keep working).
// Owner panel only, with a fresh authenticator code and a reason, written to the owner audit log.

// Switch names.
const (
	KillUploads  = "uploads"
	KillSignups  = "signups"
	KillPayments = "payments"
	KillAds      = "ads"
	KillMusic    = "music"
)

// KillSwitchNames lists every switch.
var KillSwitchNames = []string{KillUploads, KillSignups, KillPayments, KillAds, KillMusic}

// KillSwitches is the stored state (one keyed record).
type KillSwitches struct {
	ID        int64    `rx:",id" json:"-"`
	Key       string   `rx:"Key" json:"-"`
	Off       []string `rx:"Off" json:"off"` // switched-off features
	Reason    string   `rx:"Reason" json:"reason"`
	ChangedBy int64    `rx:"ChangedBy" json:"changedBy"`
	ChangedMs int64    `rx:"ChangedMs" json:"changedMs"`
}

const killKey = "kill-switches"

func (s *Service) loadKillLocked(ctx context.Context) (*KillSwitches, error) {
	var k KillSwitches
	ok, err := s.getKeyed(ctx, fMod, "KillSwitches", killKey, &k, func() string { return k.Key })
	if err != nil {
		return nil, err
	}
	if !ok {
		k = KillSwitches{ID: hid(killKey), Key: killKey}
	}
	if k.Off == nil {
		k.Off = []string{}
	}
	return &k, nil
}

// KillState returns the current switches.
func (s *Service) KillState(ctx context.Context) (*KillSwitches, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadKillLocked(ctx)
}

// pausedLocked reports whether a feature is switched off. Callers hold s.mu. A read failure counts as
// "not paused" for reads of the switch only when the store itself is failing, which every caller then hits
// anyway; the error is returned so callers fail.
func (s *Service) pausedLocked(ctx context.Context, name string) error {
	k, err := s.loadKillLocked(ctx)
	if err != nil {
		return err
	}
	for _, o := range k.Off {
		if o == name {
			return aerr(503, "paused", "%s are paused by the store owner for now; try again later", killLabel(name))
		}
	}
	return nil
}

// paused is pausedLocked for callers that do not hold s.mu.
func (s *Service) paused(ctx context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pausedLocked(ctx, name)
}

func killLabel(n string) string {
	switch n {
	case KillSignups:
		return "new sign-ups"
	case KillMusic:
		return "music streams"
	}
	return n
}

// SetKillSwitches replaces the set of switched-off features.
func (s *Service) SetKillSwitches(ctx context.Context, owner int64, ownerIP string, off []string, reason string) (*KillSwitches, error) {
	reason = strings.TrimSpace(reason)
	if len(reason) < 3 || len(reason) > 500 {
		return nil, aerr(400, "reason_required", "write a reason of 3 to 500 characters")
	}
	seen := map[string]bool{}
	clean := []string{}
	for _, o := range off {
		ok := false
		for _, n := range KillSwitchNames {
			ok = ok || n == o
		}
		if !ok {
			return nil, aerr(400, "bad_switch", "unknown switch %q (uploads, signups, payments, ads, music)", o)
		}
		if !seen[o] {
			seen[o] = true
			clean = append(clean, o)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k, err := s.loadKillLocked(ctx)
	if err != nil {
		return nil, err
	}
	k.Off, k.Reason, k.ChangedBy, k.ChangedMs = clean, reason, owner, s.nowMs()
	if err := s.put(ctx, fMod, "KillSwitches", k.ID, k, nil); err != nil {
		return nil, err
	}
	if err := s.ownerAuditLocked(ctx, owner, SourceOwner, "system.kill_switches", "system", ownerIP, reason, "off="+strings.Join(clean, ",")); err != nil {
		return nil, err
	}
	return k, nil
}

func (s *Service) killSwitchRoutes(pub func(string, apiHandler), own func(string, bool, func(http.ResponseWriter, *http.Request, *Account, string) error)) {
	p := "/v1/owner/panel/kill-switches"
	own("GET "+p, false, func(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
		k, err := s.KillState(r.Context())
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"state": k, "switches": KillSwitchNames})
		return nil
	})
	own("PUT "+p, true, func(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
		var in struct {
			Off    []string `json:"off"`
			Reason string   `json:"reason"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		k, err := s.SetKillSwitches(r.Context(), o.ID, ip, in.Off, in.Reason)
		if err != nil {
			return err
		}
		writeJSON(w, 200, k)
		return nil
	})
}
