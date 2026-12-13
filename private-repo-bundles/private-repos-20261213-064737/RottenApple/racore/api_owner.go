package racore

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Owner panel and appeal routes. Everything under /v1/owner/panel is owner-only (OwnerGate: owner role, email on
// the allowlist, authenticator, short session) and every change also needs a fresh authenticator code.

func (s *Service) ownerRoutes(mux *http.ServeMux, pub func(string, apiHandler), ses func(string, bool, apiHandler)) {
	own := func(pattern string, fresh bool, h func(w http.ResponseWriter, r *http.Request, owner *Account, ip string) error) {
		ses(pattern, true, func(w http.ResponseWriter, r *http.Request) error {
			sess, a := sessOf(r)
			if err := s.OwnerGate(r.Context(), sess, a); err != nil {
				return err
			}
			if fresh {
				if err := s.RequireFresh2FA(sess); err != nil {
					return err
				}
			}
			return h(w, r, a, s.HashIP(s.clientIP(r)))
		})
	}
	p := "/v1/owner/panel"
	own("GET "+p+"/overview", false, s.hOwnerOverview)
	own("GET "+p+"/rules", false, func(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
		writeJSON(w, 200, map[string]interface{}{"rules": Rules()})
		return nil
	})
	own("GET "+p+"/users", false, s.hOwnerUsers)
	own("GET "+p+"/users/{id}", false, s.hOwnerUser)
	own("GET "+p+"/users/{id}/signal", false, func(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		l, err := s.ExportSignal(r.Context(), id, "abuse")
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"signals": l, "note": "Send these to the other app's owner panel. They are plain sha256 hashes."})
		return nil
	})
	own("POST "+p+"/users/{id}/apps", true, s.hOwnerUserApps)
	own("POST "+p+"/until/preview", false, func(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
		var in UntilInput
		if err := decode(r, &in); err != nil {
			return err
		}
		pv, err := s.ResolveUntil(in)
		if err != nil {
			return err
		}
		writeJSON(w, 200, pv)
		return nil
	})
	own("POST "+p+"/sanctions/plan", false, s.hOwnerPlan)
	own("POST "+p+"/sanctions", true, s.hOwnerApply)
	own("GET "+p+"/sanctions", false, func(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
		acct, _ := strconv.ParseInt(r.URL.Query().Get("account"), 10, 64)
		l, err := s.Sanctions(r.Context(), acct)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"sanctions": l})
		return nil
	})
	own("POST "+p+"/sanctions/{id}/lift", true, func(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		var in struct {
			Note string `json:"note"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		if len(strings.TrimSpace(in.Note)) < 3 {
			return aerr(400, "reason_required", "write why you are lifting it")
		}
		sn, err := s.LiftSanction(r.Context(), o.ID, ip, id, in.Note)
		if err != nil {
			return err
		}
		writeJSON(w, 200, sn)
		return nil
	})
	own("GET "+p+"/appeals", false, func(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
		l, err := s.OwnerAppeals(r.Context())
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"appeals": l})
		return nil
	})
	own("POST "+p+"/appeals/{id}/decision", true, func(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		var in struct {
			Accept         bool   `json:"accept"`
			Reason         string `json:"reason"`
			AllowAgainDays int    `json:"allowAgainDays"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		if in.AllowAgainDays < 0 || in.AllowAgainDays > 365 {
			return aerr(400, "bad_cooldown", "the cooldown is 0 to 365 days")
		}
		ap, err := s.DecideAppeal(r.Context(), o.ID, ip, id, in.Accept, in.Reason, time.Duration(in.AllowAgainDays)*24*time.Hour)
		if err != nil {
			return err
		}
		writeJSON(w, 200, ap)
		return nil
	})
	own("GET "+p+"/appeals/{id}/attachment", false, func(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		ap, err := s.loadAppeal(r.Context(), id)
		if err != nil || ap.AttachPack == "" {
			return errNotFound
		}
		rc, err := s.st.PackGet(r.Context(), packAppeals, ap.AttachPack)
		if err != nil {
			return err
		}
		defer rc.Close()
		s.ownerAudit(r.Context(), o.ID, SourceOwner, "appeal.attachment_opened", "appeal:"+itoa(id), ip, "reading evidence", "")
		w.Header().Set("Content-Type", ap.AttachMime)
		w.Header().Set("Content-Disposition", `attachment; filename="appeal-`+itoa(id)+`"`)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, no-store")
		buf := make([]byte, 32<<10)
		for {
			n, err := rc.Read(buf)
			if n > 0 {
				w.Write(buf[:n])
			}
			if err != nil {
				return nil
			}
		}
	})
	own("GET "+p+"/queue", false, func(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
		l, err := s.OwnerQueue(r.Context())
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"items": l})
		return nil
	})
	own("POST "+p+"/queue/{id}/decision", true, s.hOwnerQueueDecision)
	own("POST "+p+"/signals/import", true, func(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
		var in CrossAppSignal
		if err := decode(r, &in); err != nil {
			return err
		}
		it, err := s.ImportSignal(r.Context(), o.ID, ip, in)
		if err != nil {
			return err
		}
		writeJSON(w, 201, it)
		return nil
	})
	own("GET "+p+"/audit", false, func(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
		n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if n <= 0 || n > 500 {
			n = 200
		}
		l, err := s.OwnerAuditLog(r.Context(), n)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"entries": l})
		return nil
	})
	own("GET "+p+"/audit/verify", false, func(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
		rep, err := s.VerifyOwnerAudit(r.Context())
		if err != nil {
			return err
		}
		writeJSON(w, 200, rep)
		return nil
	})
	own("GET "+p+"/apps", false, func(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
		l, err := s.OwnerApps(r.Context(), r.URL.Query().Get("q"))
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"apps": l})
		return nil
	})
	own("POST "+p+"/apps/{id}/moderate", true, func(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		var in struct {
			State  string      `json:"state"`
			Reason string      `json:"reason"`
			Until  *UntilInput `json:"until"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		var until int64
		if in.State == "held" && in.Until != nil && !in.Until.Forever {
			pv, err := s.ResolveUntil(*in.Until)
			if err != nil {
				return err
			}
			until = pv.EndsMs
		}
		if err := s.OwnerSetApp(r.Context(), o.ID, ip, id, in.State, in.Reason, until); err != nil {
			return err
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
		return nil
	})

	own("GET "+p+"/analytics", false, func(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
		if s.analytics == nil {
			writeJSON(w, 200, map[string]interface{}{"stub": true, "enabled": false, "rows": []AnalyticsRow{}, "note": "The analytics receiver is a stub and is off."})
			return nil
		}
		rows, hidden := s.analytics.summary()
		if rows == nil {
			rows = []AnalyticsRow{}
		}
		writeJSON(w, 200, map[string]interface{}{"stub": true, "enabled": true, "minCohort": MinCohort, "rows": rows, "hiddenCuts": hidden,
			"note": "STUB: counters in memory only, lost on restart. A cut with fewer than 5 installs is hidden."})
		return nil
	})
	s.revocationRoutes(pub, own)
	own("GET /v1/owner/panel/dev-2fa", false, func(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
		l, err := s.DevTwoFAStates(r.Context())
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"developers": l})
		return nil
	})
	s.deletionOwnerRoutes(own)
	s.killSwitchRoutes(pub, own)
	s.analyticsRoutes(pub)
	s.coreRoutes(ses)
	s.coreGameRoutes(ses)
	s.walletRoutes(ses)
	s.stripeRoutes(pub, ses)
	s.legalRoutes(pub, ses)

	// the person's side
	pub("POST /v1/appeals", s.hAppealSubmit)
	pub("POST /v1/appeals/status", s.hAppealStatus)
	ses("GET /v1/me/notices", false, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		l, err := s.MyNotices(r.Context(), a)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"notices": l})
		return nil
	})
	ses("POST /v1/catalog/apps/{id}/report", true, func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		var in struct {
			Reason string `json:"reason"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		_, a := sessOf(r)
		if err := s.ReportApp(r.Context(), a, id, in.Reason); err != nil {
			return err
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
		return nil
	})
}

func (s *Service) hOwnerOverview(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
	ctx := r.Context()
	recs, err := s.st.List(ctx, fAccounts, "Account")
	if err != nil {
		return err
	}
	apps, err := s.allApps(ctx)
	if err != nil {
		return err
	}
	ap, err := s.OwnerAppeals(ctx)
	if err != nil {
		return err
	}
	q, err := s.OwnerQueue(ctx)
	if err != nil {
		return err
	}
	sans, err := s.Sanctions(ctx, 0)
	if err != nil {
		return err
	}
	chain, err := s.VerifyOwnerAudit(ctx)
	if err != nil {
		return err
	}
	openAppeals, openQueue, active, held := 0, 0, 0, 0
	for _, a := range ap {
		if a.Status == AppealOpen {
			openAppeals++
		}
	}
	for _, i := range q {
		if i.State == "open" {
			openQueue++
		}
	}
	for _, sn := range sans {
		if sn.Active && (sn.EndsMs == 0 || sn.EndsMs > s.nowMs()) {
			active++
		}
	}
	for _, a := range apps {
		if a.modHidden(s.nowMs()) {
			held++
		}
	}
	writeJSON(w, 200, map[string]interface{}{"accounts": len(recs), "apps": len(apps), "appsHidden": held, "openAppeals": openAppeals, "openQueue": openQueue,
		"activeSanctions": active, "auditChain": chain, "owner": o.Email})
	return nil
}

type ownerUserRow struct {
	ID      int64    `json:"id"`
	Email   string   `json:"email"`
	Roles   []string `json:"roles"`
	Status  string   `json:"status"`
	AgeBand string   `json:"ageBand"`
	Created int64    `json:"createdMs"`
	Strikes int      `json:"strikes"`
}

func (s *Service) hOwnerUsers(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
	ctx := r.Context()
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	status := r.URL.Query().Get("status")
	recs, err := s.st.List(ctx, fAccounts, "Account")
	if err != nil {
		return err
	}
	s.mu.Lock()
	strikes, err := s.allStrikesLocked(ctx)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	cnt := map[int64]int{}
	now := s.nowMs()
	for _, st := range strikes {
		if !st.Cleared && st.ExpiresMs > now {
			cnt[st.Account]++
		}
	}
	out := []ownerUserRow{}
	for _, rec := range recs {
		var a Account
		if err := DecodeRecord(rec.ID, rec.Body, &a); err != nil {
			return err
		}
		a.ID = rec.ID
		st := s.effectiveStatus(&a)
		if q != "" && !strings.Contains(a.EmailFolded, q) && q != itoa(a.ID) {
			continue
		}
		if status != "" && status != st {
			continue
		}
		out = append(out, ownerUserRow{ID: a.ID, Email: a.Email, Roles: a.Roles, Status: st, AgeBand: a.AgeBand, Created: a.CreatedMs, Strikes: cnt[a.ID]})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if len(out) > 200 {
		out = out[:200]
	}
	writeJSON(w, 200, map[string]interface{}{"users": out})
	return nil
}

func shortHash(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}

func (s *Service) hOwnerUser(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	a, err := s.loadAccount(ctx, id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	links, err := s.linksLocked(ctx, id)
	var shared []SharedIP
	if err == nil {
		shared, err = s.sharedIPsLocked(ctx, links.IPs)
	}
	var strikes []Strike
	var appeals []Appeal
	if err == nil {
		var all []Strike
		if all, err = s.allStrikesLocked(ctx); err == nil {
			for _, st := range all {
				if st.Account == id {
					strikes = append(strikes, st)
				}
			}
		}
	}
	if err == nil {
		var all []Appeal
		if all, err = s.allAppealsLocked(ctx); err == nil {
			for _, ap := range all {
				if ap.Account == id {
					appeals = append(appeals, ap)
				}
			}
		}
	}
	var apps []CatalogApp
	var team *Team
	if err == nil {
		team, err = s.teamOfLocked(ctx, id)
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if team != nil {
		all, err := s.allApps(ctx)
		if err != nil {
			return err
		}
		for _, ca := range all {
			if ca.Team == team.ID {
				apps = append(apps, ca)
			}
		}
	}
	sans, err := s.Sanctions(ctx, id)
	if err != nil {
		return err
	}
	ips := []map[string]interface{}{}
	for _, sh := range shared {
		ips = append(ips, map[string]interface{}{"id": shortHash(sh.IP), "accounts": sh.Accounts, "shared": sh.Accounts > 1})
	}
	devs := []string{}
	for _, d := range links.Devices {
		devs = append(devs, shortHash(sha256hex(d)))
	}
	if strikes == nil {
		strikes = []Strike{}
	}
	if appeals == nil {
		appeals = []Appeal{}
	}
	if apps == nil {
		apps = []CatalogApp{}
	}
	s.ownerAudit(ctx, o.ID, SourceOwner, "user.viewed", "account:"+itoa(id), ip, "owner panel", "metadata only")
	writeJSON(w, 200, map[string]interface{}{
		"account": map[string]interface{}{"id": a.ID, "email": a.Email, "roles": a.Roles, "status": s.effectiveStatus(a), "ageBand": a.AgeBand, "flags": a.Flags,
			"createdMs": a.CreatedMs, "bannedUntilMs": a.BannedUntilMs, "restrictedUntilMs": a.RestrictedUntilMs, "terminatedMs": a.TerminatedMs},
		"ips": ips, "devices": devs, "sanctions": sans, "strikes": strikes, "appeals": appeals, "apps": apps,
		"note": "Addresses are stored only as salted hashes and shown shortened; devices as shortened hashes. Content is not shown.",
	})
	return nil
}

func (s *Service) hOwnerUserApps(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		State  string `json:"state"`
		Reason string `json:"reason"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	n, err := s.OwnerSetUserApps(r.Context(), o.ID, ip, id, in.State, in.Reason)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]int{"apps": n})
	return nil
}

type sanctionBody struct {
	Account   int64       `json:"account"`
	Kind      string      `json:"kind"`
	Until     *UntilInput `json:"until"`
	Reason    string      `json:"reason"`
	Immediate bool        `json:"immediate"`
	ConfirmIP bool        `json:"confirmIp"`
	// ConfirmEndsMs must equal the time the preview showed (0 for forever): the owner confirms the absolute instant.
	ConfirmEndsMs *int64 `json:"confirmEndsMs"`
}

func (s *Service) untilFor(kind string, until *UntilInput) (*UntilPreview, error) {
	switch kind {
	case SKick:
		return &UntilPreview{Human: "now (sessions end once)"}, nil
	case STerminate:
		return &UntilPreview{Forever: true, Human: "forever (the account is deleted)"}, nil
	}
	if until == nil {
		return nil, aerr(400, "until_required", "choose forever, or a date and time")
	}
	return s.ResolveUntil(*until)
}

func (s *Service) hOwnerPlan(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
	var in sanctionBody
	if err := decode(r, &in); err != nil {
		return err
	}
	pv, err := s.untilFor(in.Kind, in.Until)
	if err != nil {
		return err
	}
	plan, err := s.PlanSanction(r.Context(), SanctionInput{Kind: in.Kind, Account: in.Account, Actor: o.ID, Source: SourceOwner})
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"plan": plan, "until": pv})
	return nil
}

func (s *Service) hOwnerApply(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
	var in sanctionBody
	if err := decode(r, &in); err != nil {
		return err
	}
	pv, err := s.untilFor(in.Kind, in.Until)
	if err != nil {
		return err
	}
	if in.ConfirmEndsMs == nil || *in.ConfirmEndsMs != pv.EndsMs {
		return aerr(409, "confirm_time", "confirm the end time shown in the preview (%s) before applying", pv.Human)
	}
	sn, err := s.ApplySanction(r.Context(), SanctionInput{Kind: in.Kind, Account: in.Account, EndsMs: pv.EndsMs, Reason: in.Reason, Source: SourceOwner, Actor: o.ID,
		ActorIP: ip, Immediate: in.Immediate, ConfirmedIP: in.ConfirmIP})
	if err != nil {
		return err
	}
	writeJSON(w, 201, sn)
	return nil
}

func (s *Service) hOwnerQueueDecision(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Approve   bool        `json:"approve"`
		Note      string      `json:"note"`
		Kind      string      `json:"kind"`
		Until     *UntilInput `json:"until"`
		Reason    string      `json:"reason"`
		Confirm   *int64      `json:"confirmEndsMs"`
		Immediate bool        `json:"immediate"`
		ConfirmIP bool        `json:"confirmIp"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	d := QueueDecision{Approve: in.Approve, Note: in.Note}
	if in.Approve && in.Kind != "" {
		pv, err := s.untilFor(in.Kind, in.Until)
		if err != nil {
			return err
		}
		if in.Confirm == nil || *in.Confirm != pv.EndsMs {
			return aerr(409, "confirm_time", "confirm the end time shown in the preview (%s) before applying", pv.Human)
		}
		d.Sanction = &SanctionInput{Kind: in.Kind, EndsMs: pv.EndsMs, Reason: in.Reason, Immediate: in.Immediate, ConfirmedIP: in.ConfirmIP}
	}
	it, err := s.DecideQueueItem(r.Context(), o.ID, ip, id, d)
	if err != nil {
		return err
	}
	writeJSON(w, 200, it)
	return nil
}

// ---- the person's side

func (s *Service) hAppealSubmit(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Email      string `json:"email"`
		Password   string `json:"password"`
		Reference  string `json:"reference"` // S-12
		Text       string `json:"text"`
		Attachment string `json:"attachment"` // base64, optional, up to 1 MB
		AttachName string `json:"attachName"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return aerr(400, "bad_json", "the request body is not valid for this endpoint")
	}
	ref := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(in.Reference)), "S-")
	sid, err := strconv.ParseInt(ref, 10, 64)
	if err != nil || sid <= 0 {
		return aerr(400, "bad_reference", "enter the reference from the message you were shown, like S-12")
	}
	var att []byte
	if in.Attachment != "" {
		if att, err = base64.StdEncoding.DecodeString(in.Attachment); err != nil {
			return aerr(400, "bad_attachment", "the attachment could not be read")
		}
	}
	ap, err := s.SubmitAppeal(r.Context(), AppealInput{Email: in.Email, Password: in.Password, IP: s.clientIP(r), Sanction: sid, Text: in.Text, Attachment: att, AttachName: in.AttachName})
	if err != nil {
		return err
	}
	writeJSON(w, 201, map[string]interface{}{"id": ap.ID, "status": ap.Status, "message": "Your appeal was received. The owner will read it; you can check the answer with your email and password."})
	return nil
}

func (s *Service) hAppealStatus(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	l, err := s.AppealStatus(r.Context(), in.Email, in.Password, s.clientIP(r))
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"appeals": l})
	return nil
}
