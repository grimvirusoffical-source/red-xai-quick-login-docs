package racore

import (
	"bytes"
	"context"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Appeals (shared spec §3). A person appeals ONE sanction; it works while the account is banned, because it
// is proved with the account's email and password, not with a session. One open appeal per sanction, rate
// limited. The owner accepts (lifts the action, clears the strike) or declines (with a reason the person sees;
// optionally allowing one more appeal after a cooldown).

const (
	packAppeals     = "appeals"
	maxAppealText   = 2000
	maxAppealAttach = 1 << 20
)

func (s *Service) loadAppeal(ctx context.Context, id int64) (*Appeal, error) {
	var a Appeal
	ok, err := s.get(ctx, fMod, "Appeal", id, &a)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errNotFound
	}
	return &a, nil
}

func (s *Service) allAppealsLocked(ctx context.Context) ([]Appeal, error) {
	recs, err := s.st.List(ctx, fMod, "Appeal")
	if err != nil {
		return nil, err
	}
	var out []Appeal
	for _, r := range recs {
		var a Appeal
		if err := DecodeRecord(r.ID, r.Body, &a); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// AppealInput is a submission. Attachment is optional (png, jpeg, pdf or plain text, up to 1 MB).
type AppealInput struct {
	Email, Password, IP string
	Sanction            int64
	Text                string
	Attachment          []byte
	AttachName          string
}

// SubmitAppeal files an appeal for a sanction on the person's own account (or, for an automatic network
// block that names no account, from any account that exists).
func (s *Service) SubmitAppeal(ctx context.Context, in AppealInput) (*Appeal, error) {
	ipHash := s.HashIP(in.IP)
	if blocked, _ := s.lim.Blocked("login-ip:" + ipHash); blocked {
		return nil, aerr(429, "too_many_attempts", "too many failed attempts; try again later")
	}
	if n := s.events.count("appeal-ip:"+ipHash, time.Hour); n >= 5 {
		e := aerr(429, "too_many_appeals", "too many appeals from this network; try again in an hour")
		e.RetryAfter = 3600
		return nil, e
	}
	s.events.add("appeal-ip:" + ipHash)
	text := strings.TrimSpace(in.Text)
	if len(text) < 10 || len(text) > maxAppealText {
		return nil, aerr(400, "bad_text", "explain in 10 to %d characters why this should be lifted", maxAppealText)
	}
	acct, err := s.AccountByEmail(ctx, in.Email)
	if err != nil && err != errNotFound {
		return nil, err
	}
	hash := s.dummy
	if acct != nil {
		hash = acct.PassHash
	}
	if !VerifySecret(in.Password, hash) || acct == nil {
		s.lim.Fail("login-ip:" + ipHash)
		return nil, aerr(401, "bad_credentials", "email or password is wrong")
	}
	if n := s.events.count("appeal-acct:"+itoa(acct.ID), 24*time.Hour); n >= 5 {
		return nil, aerr(429, "too_many_appeals", "you have sent several appeals today; wait a day")
	}
	mime := ""
	if len(in.Attachment) > 0 {
		if len(in.Attachment) > maxAppealAttach {
			return nil, aerr(413, "attachment_too_large", "the attachment may be at most 1 MB")
		}
		mime = http.DetectContentType(in.Attachment)
		switch {
		case strings.HasPrefix(mime, "image/png"), strings.HasPrefix(mime, "image/jpeg"), strings.HasPrefix(mime, "application/pdf"), strings.HasPrefix(mime, "text/plain"):
		default:
			return nil, aerr(422, "bad_attachment", "attach a PNG, JPEG, PDF or text file")
		}
	}
	s.mu.Lock()
	sn, err := s.loadSanction(ctx, in.Sanction)
	if err != nil || !sn.Active || (sn.Account != 0 && sn.Account != acct.ID) {
		s.mu.Unlock()
		return nil, errNotFound // not yours, or not in force: no hint which
	}
	if sn.Kind == SKick {
		s.mu.Unlock()
		return nil, aerr(400, "not_appealable", "a kick ends your sessions and has no lasting effect; sign in again")
	}
	all, err := s.allAppealsLocked(ctx)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	for _, ap := range all {
		if ap.Sanction != sn.ID {
			continue
		}
		if ap.Status == AppealOpen {
			s.mu.Unlock()
			return nil, aerr(409, "appeal_open", "you already have an open appeal for this; we will answer it")
		}
		if ap.Status == AppealDeclined && ap.Account == acct.ID && (ap.AllowAgainMs == 0 || s.nowMs() < ap.AllowAgainMs) {
			s.mu.Unlock()
			msg := "this appeal was declined and cannot be appealed again"
			if ap.AllowAgainMs != 0 {
				msg = "this appeal was declined; you may appeal again after " + time.UnixMilli(ap.AllowAgainMs).UTC().Format("2006-01-02 15:04 UTC")
			}
			return nil, aerr(409, "appeal_closed", "%s", msg)
		}
	}
	id, err := s.nextID(ctx, fMod, "appeal")
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	s.mu.Unlock()
	ap := &Appeal{ID: id, Account: acct.ID, Sanction: sn.ID, Text: text, Status: AppealOpen, CreatedMs: s.nowMs()}
	if len(in.Attachment) > 0 {
		name := "appeal-" + itoa(id)
		if err := s.st.PackPut(ctx, packAppeals, name, bytes.NewReader(in.Attachment), int64(len(in.Attachment)), sha256hex(string(in.Attachment))); err != nil {
			return nil, err
		}
		an, _ := cleanText(in.AttachName, 80)
		ap.AttachPack, ap.AttachName, ap.AttachMime = name, an, mime
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.put(ctx, fMod, "Appeal", id, ap, nil); err != nil {
		return nil, err
	}
	s.events.add("appeal-acct:" + itoa(acct.ID))
	if err := s.ownerAuditLocked(ctx, acct.ID, "user", "appeal.submitted", "sanction:"+itoa(sn.ID), ipHash, "", "appeal "+itoa(id)); err != nil {
		s.cfg.Logf("owner audit write failed: %v", err)
	}
	return ap, nil
}

// AppealStatus lets a person (proved by email and password) see their appeals and the owner's answers.
func (s *Service) AppealStatus(ctx context.Context, email, password, ip string) ([]Appeal, error) {
	ipHash := s.HashIP(ip)
	if blocked, _ := s.lim.Blocked("login-ip:" + ipHash); blocked {
		return nil, aerr(429, "too_many_attempts", "too many failed attempts; try again later")
	}
	acct, err := s.AccountByEmail(ctx, email)
	if err != nil && err != errNotFound {
		return nil, err
	}
	hash := s.dummy
	if acct != nil {
		hash = acct.PassHash
	}
	if !VerifySecret(password, hash) || acct == nil {
		s.lim.Fail("login-ip:" + ipHash)
		return nil, aerr(401, "bad_credentials", "email or password is wrong")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.allAppealsLocked(ctx)
	if err != nil {
		return nil, err
	}
	out := []Appeal{}
	for _, a := range all {
		if a.Account == acct.ID {
			out = append(out, a)
		}
	}
	return out, nil
}

// AppealView is an appeal with what the owner needs to judge it.
type AppealView struct {
	Appeal
	Email    string     `json:"email"`
	Sanction *Sanction  `json:"sanctionRecord"`
	History  []Sanction `json:"history"`
	Strikes  []Strike   `json:"strikes"`
}

// OwnerAppeals lists appeals, open ones first (oldest first), then decided ones (newest first).
func (s *Service) OwnerAppeals(ctx context.Context) ([]AppealView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.allAppealsLocked(ctx)
	if err != nil {
		return nil, err
	}
	sans, err := s.allSanctionsLocked(ctx)
	if err != nil {
		return nil, err
	}
	strikes, err := s.allStrikesLocked(ctx)
	if err != nil {
		return nil, err
	}
	var open, done []AppealView
	for _, a := range all {
		v := AppealView{Appeal: a, History: []Sanction{}, Strikes: []Strike{}}
		if t, err := s.loadAccount(ctx, a.Account); err == nil {
			v.Email = t.Email
		}
		for i := range sans {
			if sans[i].ID == a.Sanction {
				sn := sans[i]
				v.Sanction = &sn
			}
			if sans[i].Account == a.Account {
				v.History = append(v.History, sans[i])
			}
		}
		for _, st := range strikes {
			if st.Account == a.Account {
				v.Strikes = append(v.Strikes, st)
			}
		}
		if a.Status == AppealOpen {
			open = append(open, v)
		} else {
			done = append([]AppealView{v}, done...)
		}
	}
	out := append(open, done...)
	if out == nil {
		out = []AppealView{}
	}
	return out, nil
}

// DecideAppeal accepts or declines. Accepting lifts the sanction and clears the strike behind it; declining
// needs a reason (shown to the person) and may allow one more appeal after cooldown.
func (s *Service) DecideAppeal(ctx context.Context, owner int64, ownerIP string, id int64, accept bool, reason string, allowAgainAfter time.Duration) (*Appeal, error) {
	reason = strings.TrimSpace(reason)
	if len(reason) < 3 || len(reason) > 500 {
		return nil, aerr(400, "reason_required", "write a reason of 3 to 500 characters; the person will see it")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ap, err := s.loadAppeal(ctx, id)
	if err != nil {
		return nil, err
	}
	if ap.Status != AppealOpen {
		return nil, aerr(409, "already_decided", "this appeal was already decided")
	}
	if accept {
		sn, err := s.loadSanction(ctx, ap.Sanction)
		if err != nil {
			return nil, err
		}
		if sn.Active {
			if _, err := s.liftLocked(ctx, owner, ownerIP, sn.ID, "appeal accepted: "+reason, "sanction.lifted_by_appeal"); err != nil {
				return nil, err
			}
		}
		if sn.Strike != 0 {
			var st Strike
			if ok, err := s.get(ctx, fMod, "Strike", sn.Strike, &st); err == nil && ok && !st.Cleared {
				st.Cleared = true
				if err := s.put(ctx, fMod, "Strike", st.ID, &st, nil); err != nil {
					return nil, err
				}
			}
		}
		ap.Status = AppealAccepted
	} else {
		ap.Status = AppealDeclined
		if allowAgainAfter > 0 {
			ap.AllowAgainMs = s.nowMs() + allowAgainAfter.Milliseconds()
		}
	}
	ap.Decision, ap.DecidedBy, ap.DecidedMs = reason, owner, s.nowMs()
	if err := s.put(ctx, fMod, "Appeal", ap.ID, ap, nil); err != nil {
		return nil, err
	}
	kind := "appeal.declined"
	if accept {
		kind = "appeal.accepted"
	}
	if err := s.ownerAuditLocked(ctx, owner, SourceOwner, kind, "appeal:"+itoa(ap.ID), ownerIP, reason, "sanction "+itoa(ap.Sanction)); err != nil {
		s.cfg.Logf("owner audit write failed: %v", err)
	}
	return ap, nil
}
