package racore

import (
	"context"
	"sort"
	"strings"
	"time"
)

// Moderation (SPEC §5): warn, kick, ban, unban, IP ban, device ban, developer approval, the
// hierarchy rules, and the owner's approvals queue.
//
// Atomicity: RedX has no multi-file transaction, so execution is made idempotent instead. Every
// effect is keyed by the action id or is a set-to-value write, effects run in a fixed order
// (ban record before account), an action stays in state "executing" until all effects and the
// audit entry are written, and ResumeActions re-runs any "executing" action (called at start-up).

const auditModBase = int64(1) << 50

func modAuditID(action, n int64) int64 { return auditModBase + action*4 + n }

const (
	warnLifetime     = 180 * 24 * time.Hour
	defaultIPBan     = 30 * 24 * time.Hour
	approvalConfigID = int64(1)
)

// Reason codes (SPEC §5.1).
var reasonCodes = map[string]bool{"malware": true, "fraud": true, "illegal_content": true, "harassment": true,
	"chargeback_abuse": true, "ban_evasion": true, "other": true}

// ModRequest asks for a moderation command.
type ModRequest struct {
	Command    string
	Account    int64         // target account for warn, kick, ban, unban, approve-dev
	IP         string        // raw IP for ip-ban / unban-ip; only a salted hash is stored
	DeviceID   string        // for device-ban / unban-device
	ReasonCode string        // one of reasonCodes (required except for unban commands)
	Reason     string        // free text, required with ReasonCode
	Duration   time.Duration // 0 = permanent for ban and device-ban, 30 days for ip-ban
	Permanent  bool          // ip-ban only: permanent needs the owner
}

// ModOutcome is the result of Moderate.
type ModOutcome struct {
	Action *ModAction
	Queued bool // true when the owner has to approve first
}

func cmdCap(cmd string) (Cap, bool) {
	switch cmd {
	case CmdWarn, CmdKick:
		return CapWarnKick, true
	case CmdBan, CmdIPBan, CmdDeviceBan:
		return CapBan, true
	case CmdUnban, CmdUnbanIP:
		return CapUnban, true
	case CmdUnbanDev:
		return CapUnbanDevice, true
	case CmdApproveDev:
		return CapApproveDev, true
	}
	return "", false
}

func cmdKind(cmd string) string {
	switch cmd {
	case CmdIPBan, CmdUnbanIP:
		return "ip"
	case CmdDeviceBan, CmdUnbanDev:
		return "device"
	}
	return "account"
}

func (s *Service) loadAction(ctx context.Context, id int64) (*ModAction, error) {
	var a ModAction
	ok, err := s.get(ctx, fMod, "ModAction", id, &a)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errNotFound
	}
	return &a, nil
}

func (s *Service) putAction(ctx context.Context, a *ModAction) error {
	return s.put(ctx, fMod, "ModAction", a.ID, a, nil)
}

// seenAccounts returns the accounts seen with an IP hash or device id.
func (s *Service) seenAccounts(ctx context.Context, boxName, key string) ([]int64, error) {
	var sn Seen
	ok, err := s.getKeyed(ctx, fMod, boxName, key, &sn, func() string { return sn.Key })
	if err != nil || !ok {
		return nil, err
	}
	return sn.Accounts, nil
}

// validate applies capability, hierarchy and conflict rules to an action as it stands now. It is
// used when a command is requested and again when the owner decides, so a stale queued command is
// caught. Expected failures are *APIError; anything else is an internal error.
func (s *Service) validate(ctx context.Context, actor *Account, a *ModAction, ownIPHash string) error {
	if st := s.effectiveStatus(actor); st != StatusActive {
		return aerr(403, st, "your account is %s", st)
	}
	c, ok := cmdCap(a.Command)
	if !ok {
		return aerr(400, "bad_command", "unknown command %q", a.Command)
	}
	if !actor.Can(c) {
		return errForbidden
	}
	switch a.TargetKind {
	case "account":
		if a.Target == actor.ID {
			return aerr(403, "cannot_target_self", "you cannot run %s on yourself", a.Command)
		}
		t, err := s.loadAccount(ctx, a.Target)
		if err != nil {
			return aerr(404, "no_such_account", "no such account")
		}
		if t.HasRole(RoleOwner) {
			return aerr(403, "target_is_owner", "no moderation command can be run on the owner")
		}
		if t.HasRole(RoleAdmin) && !actor.Can(CapModOnAdmin) {
			return aerr(403, "target_is_admin", "only the owner can run commands on an admin")
		}
		switch a.Command {
		case CmdBan:
			if s.effectiveStatus(t) == StatusBanned {
				return aerr(409, "already_banned", "that account is already banned")
			}
		case CmdUnban:
			if s.effectiveStatus(t) != StatusBanned || t.ActiveBan == 0 {
				return aerr(409, "not_banned", "that account is not banned")
			}
			if !actor.HasRole(RoleOwner) {
				var b Ban
				if ok, err := s.get(ctx, fMod, "Ban", t.ActiveBan, &b); err != nil {
					return err
				} else if ok && b.Actor != actor.ID {
					return aerr(403, "not_your_ban", "admins can only lift bans they issued")
				}
			}
		case CmdApproveDev:
			if t.HasRole(RoleDev) {
				return aerr(409, "already_dev", "that account is already a developer")
			}
			if s.effectiveStatus(t) != StatusActive {
				return aerr(409, "account_not_active", "that account is not active")
			}
		}
	case "ip", "device":
		boxName, banBox := "IpSeen", "IpBan"
		if a.TargetKind == "device" {
			boxName, banBox = "DeviceSeen", "DeviceBan"
		}
		if a.TargetKey == "" {
			return aerr(400, "bad_target", "a target is required")
		}
		assoc, err := s.seenAccounts(ctx, boxName, a.TargetKey)
		if err != nil {
			return err
		}
		banning := a.Command == CmdIPBan || a.Command == CmdDeviceBan
		if banning {
			// Self-protection and hierarchy: nobody bans their own address or device, and an admin
			// cannot hit an address or device that an admin or the owner has used.
			if a.TargetKey == ownIPHash && ownIPHash != "" {
				return aerr(403, "cannot_target_self", "that is your own address")
			}
			for _, id := range assoc {
				if id == actor.ID {
					return aerr(403, "cannot_target_self", "that %s is associated with your account", a.TargetKind)
				}
				if !actor.Can(CapModOnAdmin) {
					if o, err := s.loadAccount(ctx, id); err == nil && (o.HasRole(RoleAdmin) || o.HasRole(RoleOwner)) {
						return aerr(403, "target_associated_with_staff", "that %s is associated with staff", a.TargetKind)
					}
				}
			}
		}
		var kb KeyedBan
		ok, err := s.getKeyed(ctx, fMod, banBox, a.TargetKey, &kb, func() string { return kb.Key })
		if err != nil {
			return err
		}
		active := ok && kb.Active && (kb.UntilMs == 0 || s.nowMs() < kb.UntilMs)
		switch {
		case banning && active:
			return aerr(409, "already_banned", "already banned")
		case !banning && !active:
			return aerr(409, "not_banned", "not banned")
		case a.Command == CmdUnbanIP && !actor.HasRole(RoleOwner) && kb.Actor != actor.ID:
			return aerr(403, "not_your_ban", "admins can only lift bans they issued")
		}
		if a.Command == CmdIPBan && a.DurationMs == 0 && !actor.HasRole(RoleOwner) {
			return aerr(403, "owner_required", "a permanent IP ban needs the owner")
		}
	}
	return nil
}

// ---- approvals configuration

// Approvals returns the current approvals configuration (default: off).
func (s *Service) Approvals(ctx context.Context) (*ApprovalConfig, error) {
	var c ApprovalConfig
	ok, err := s.get(ctx, fMod, "ApprovalConfig", approvalConfigID, &c)
	if err != nil {
		return nil, err
	}
	if !ok {
		return &ApprovalConfig{ID: approvalConfigID, Mode: "off", SelectedAdmins: []int64{}, Commands: []string{}}, nil
	}
	return &c, nil
}

// SetApprovals changes the approvals setting (owner only).
func (s *Service) SetApprovals(ctx context.Context, actor *Account, sess *Session, cfg ApprovalConfig) error {
	if !actor.Can(CapApprovalsConfig) {
		return errForbidden
	}
	if sess == nil || sess.Step != StepOK {
		return aerr(403, "2fa_required", "finish signing in first")
	}
	switch cfg.Mode {
	case "off", "all", "selected":
	default:
		return aerr(400, "bad_mode", "mode must be off, all or selected")
	}
	for _, c := range cfg.Commands {
		if _, ok := cmdCap(c); !ok {
			return aerr(400, "bad_command", "unknown command %q", c)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range cfg.SelectedAdmins {
		a, err := s.loadAccount(ctx, id)
		if err != nil || !a.HasRole(RoleAdmin) {
			return aerr(400, "not_an_admin", "account %d is not an admin", id)
		}
	}
	cfg.ID = approvalConfigID
	if cfg.SelectedAdmins == nil {
		cfg.SelectedAdmins = []int64{}
	}
	if cfg.Commands == nil {
		cfg.Commands = []string{}
	}
	if err := s.put(ctx, fMod, "ApprovalConfig", cfg.ID, &cfg, nil); err != nil {
		return err
	}
	return s.audit(ctx, actor.ID, "approvals.config", "", 0, cfg.Mode)
}

// needsApproval says whether this actor's command must be queued (SPEC §5.3). The owner's own
// commands never need approval, and neither do commands that are not marked A in §3.2.
func (s *Service) needsApproval(ctx context.Context, actor *Account, cmd string) (bool, error) {
	if actor.HasRole(RoleOwner) {
		return false, nil
	}
	c, _ := cmdCap(cmd)
	if !ApprovalCapable(c) {
		return false, nil
	}
	cfg, err := s.Approvals(ctx)
	if err != nil {
		return false, err
	}
	if cfg.Mode == "off" {
		return false, nil
	}
	if cfg.Mode == "selected" {
		covered := false
		for _, id := range cfg.SelectedAdmins {
			if id == actor.ID {
				covered = true
			}
		}
		if !covered {
			return false, nil
		}
	}
	return len(cfg.Commands) == 0 || contains(cfg.Commands, cmd), nil
}

// ---- requesting

// Moderate validates a command and either executes it or queues it for owner approval.
func (s *Service) Moderate(ctx context.Context, actor *Account, sess *Session, req ModRequest) (*ModOutcome, error) {
	if sess == nil || sess.Step != StepOK {
		return nil, aerr(403, "2fa_required", "finish signing in first")
	}
	c, ok := cmdCap(req.Command)
	if !ok {
		return nil, aerr(400, "bad_command", "unknown command %q", req.Command)
	}
	if !actor.Can(c) { // cheap early refusal; validate() re-checks against freshly read roles
		return nil, errForbidden
	}
	unban := req.Command == CmdUnban || req.Command == CmdUnbanIP || req.Command == CmdUnbanDev
	req.Reason = strings.TrimSpace(req.Reason)
	if !unban && req.Command != CmdApproveDev {
		if !reasonCodes[req.ReasonCode] {
			return nil, aerr(400, "bad_reason_code", "reason code must be one of malware, fraud, illegal_content, harassment, chargeback_abuse, ban_evasion, other")
		}
		if req.Reason == "" {
			return nil, aerr(400, "reason_required", "a written reason is required")
		}
	}
	if len(req.Reason) > 500 {
		return nil, aerr(400, "reason_too_long", "reason must be at most 500 characters")
	}
	if req.Duration < 0 || req.Duration > 10*365*24*time.Hour {
		return nil, aerr(400, "bad_duration", "duration is out of range")
	}
	a := &ModAction{Actor: actor.ID, Command: req.Command, TargetKind: cmdKind(req.Command), ReasonCode: req.ReasonCode, Reason: req.Reason,
		DurationMs: req.Duration.Milliseconds()}
	switch a.TargetKind {
	case "account":
		if req.Account == 0 {
			return nil, aerr(400, "bad_target", "an account is required")
		}
		a.Target = req.Account
	case "ip":
		if strings.TrimSpace(req.IP) == "" || len(req.IP) > 64 {
			return nil, aerr(400, "bad_target", "an IP address is required")
		}
		a.TargetKey = s.HashIP(req.IP)
		if req.Command == CmdIPBan && req.Duration == 0 && !req.Permanent {
			a.DurationMs = defaultIPBan.Milliseconds()
		}
	case "device":
		if req.DeviceID == "" || len(req.DeviceID) > 128 {
			return nil, aerr(400, "bad_target", "a device id is required")
		}
		a.TargetKey = req.DeviceID
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.loadAccount(ctx, actor.ID) // never trust roles carried by the caller
	if err != nil {
		return nil, errUnauthorized
	}
	if err := s.validate(ctx, cur, a, sess.IPHash); err != nil {
		return nil, err
	}
	need, err := s.needsApproval(ctx, cur, a.Command)
	if err != nil {
		return nil, err
	}
	id, err := s.nextID(ctx, fMod, "action")
	if err != nil {
		return nil, err
	}
	a.ID = id
	a.RequestedMs = s.nowMs()
	if need {
		a.State, a.NeedsApproval = StatePending, true
		a.ExpiresMs = s.now().Add(s.cfg.ApprovalTTL).UnixMilli()
		if err := s.putAction(ctx, a); err != nil {
			return nil, err
		}
		if err := s.auditFixed(ctx, modAuditID(a.ID, 0), cur.ID, "mod.request", s.subject(a), a.ID, a.Command+" queued for owner approval"); err != nil {
			return nil, err
		}
		return &ModOutcome{Action: a, Queued: true}, nil
	}
	a.State = StateExecuting
	a.DecidedBy, a.DecidedMs = cur.ID, a.RequestedMs
	if err := s.putAction(ctx, a); err != nil {
		return nil, err
	}
	if err := s.auditFixed(ctx, modAuditID(a.ID, 0), cur.ID, "mod.request", s.subject(a), a.ID, a.Command+" issued directly"); err != nil {
		return nil, err
	}
	if err := s.execute(ctx, a); err != nil {
		return nil, err
	}
	return &ModOutcome{Action: a}, nil
}

func (s *Service) subject(a *ModAction) string {
	switch a.TargetKind {
	case "ip":
		return "ip:" + a.TargetKey
	case "device":
		return "device:" + sha256hex(a.TargetKey)[:16]
	}
	return "account:" + itoa(a.Target)
}

// ---- executing

// execute runs the effects of an action in state pending or executing, idempotently.
func (s *Service) execute(ctx context.Context, a *ModAction) error {
	now := s.nowMs()
	if a.State != StateExecuting || a.UntilMs == 0 && a.DurationMs > 0 {
		a.State = StateExecuting
		if a.UntilMs == 0 && a.DurationMs > 0 {
			a.UntilMs = now + a.DurationMs
		}
		if err := s.putAction(ctx, a); err != nil {
			return err
		}
	}
	if err := s.ensureRequestAudit(ctx, a); err != nil {
		return err
	}
	outcome, err := s.applyEffects(ctx, a)
	if err != nil {
		return err
	}
	if err := s.auditFixed(ctx, modAuditID(a.ID, 2), a.DecidedBy, "mod.execute", s.subject(a), a.ID, a.Command+": "+outcome); err != nil {
		return err
	}
	a.State, a.ExecutedMs, a.Outcome = StateExecuted, now, outcome
	return s.putAction(ctx, a)
}

// ensureRequestAudit writes the "request" audit entry if a crash lost it. It never overwrites.
func (s *Service) ensureRequestAudit(ctx context.Context, a *ModAction) error {
	id := modAuditID(a.ID, 0)
	var e AuditEntry
	if ok, err := s.get(ctx, fMod, "AuditEntry", id, &e); err != nil || ok {
		return err
	}
	detail := a.Command + " issued directly"
	if a.NeedsApproval {
		detail = a.Command + " queued for owner approval"
	}
	return s.auditFixed(ctx, id, a.Actor, "mod.request", s.subject(a), a.ID, detail)
}

func (s *Service) applyEffects(ctx context.Context, a *ModAction) (string, error) {
	now := s.nowMs()
	switch a.Command {
	case CmdWarn:
		w := Warning{ID: a.ID, Account: a.Target, Reason: a.Reason, CreatedMs: a.RequestedMs, ExpiresMs: a.RequestedMs + warnLifetime.Milliseconds()}
		if err := s.put(ctx, fMod, "Warning", w.ID, &w, nil); err != nil {
			return "", err
		}
		n, err := s.activeWarnings(ctx, a.Target)
		if err != nil {
			return "", err
		}
		msg := "warning recorded"
		if n >= 3 {
			msg += "; this account has " + itoa(int64(n)) + " active warnings in 180 days: consider a timed ban"
		}
		return msg, nil
	case CmdKick:
		t, err := s.loadAccount(ctx, a.Target)
		if err != nil {
			return "", err
		}
		if t.LastKickAction != a.ID {
			t.SessionEpoch++
			t.LastKickAction = a.ID
			if err := s.put(ctx, fAccounts, "Account", t.ID, t, nil); err != nil {
				return "", err
			}
		}
		return "all sessions ended", nil
	case CmdBan:
		t, err := s.loadAccount(ctx, a.Target)
		if err != nil {
			return "", err
		}
		if t.ActiveBan == a.ID {
			return "ban already in force", nil
		}
		if t.ActiveBan != 0 { // an expired earlier ban
			var old Ban
			if ok, err := s.get(ctx, fMod, "Ban", t.ActiveBan, &old); err != nil {
				return "", err
			} else if ok && old.Active {
				old.Active = false
				if err := s.put(ctx, fMod, "Ban", old.ID, &old, nil); err != nil {
					return "", err
				}
			}
		}
		b := Ban{ID: a.ID, Account: t.ID, Actor: a.Actor, UntilMs: a.UntilMs, Reason: a.Reason, Active: true, CreatedMs: now}
		if err := s.put(ctx, fMod, "Ban", b.ID, &b, nil); err != nil { // ban record first, account second
			return "", err
		}
		t.Status, t.BannedUntilMs, t.ActiveBan = StatusBanned, a.UntilMs, a.ID
		t.SessionEpoch++
		if err := s.put(ctx, fAccounts, "Account", t.ID, t, nil); err != nil {
			return "", err
		}
		return "account banned; sessions ended; API keys frozen", nil
	case CmdUnban:
		t, err := s.loadAccount(ctx, a.Target)
		if err != nil {
			return "", err
		}
		if t.ActiveBan != 0 {
			var b Ban
			if ok, err := s.get(ctx, fMod, "Ban", t.ActiveBan, &b); err != nil {
				return "", err
			} else if ok && b.Active {
				b.Active = false
				if err := s.put(ctx, fMod, "Ban", b.ID, &b, nil); err != nil {
					return "", err
				}
			}
		}
		t.Status, t.BannedUntilMs, t.ActiveBan = StatusActive, 0, 0
		if err := s.put(ctx, fAccounts, "Account", t.ID, t, nil); err != nil {
			return "", err
		}
		return "account unbanned", nil
	case CmdIPBan, CmdDeviceBan:
		banBox, seenBox := "IpBan", "IpSeen"
		if a.Command == CmdDeviceBan {
			banBox, seenBox = "DeviceBan", "DeviceSeen"
		}
		kb := KeyedBan{ID: hid(a.TargetKey), Key: a.TargetKey, Action: a.ID, Actor: a.Actor, UntilMs: a.UntilMs, Active: true, CreatedMs: now}
		if err := s.put(ctx, fMod, banBox, kb.ID, &kb, nil); err != nil {
			return "", err
		}
		flagged := 0
		if a.Command == CmdDeviceBan { // associated accounts are flagged for review, never auto-banned (SPEC §5.5)
			assoc, err := s.seenAccounts(ctx, seenBox, a.TargetKey)
			if err != nil {
				return "", err
			}
			flag := "review:device-ban:" + itoa(a.ID)
			for _, id := range assoc {
				t, err := s.loadAccount(ctx, id)
				if err != nil || t.HasRole(RoleAdmin) || t.HasRole(RoleOwner) {
					continue
				}
				if !contains(t.Flags, flag) {
					t.Flags = append(t.Flags, flag)
					if err := s.put(ctx, fAccounts, "Account", t.ID, t, nil); err != nil {
						return "", err
					}
				}
				flagged++
			}
		}
		if flagged > 0 {
			return "device banned; " + itoa(int64(flagged)) + " associated account(s) flagged for review", nil
		}
		return "ban recorded", nil
	case CmdUnbanIP, CmdUnbanDev:
		banBox := "IpBan"
		if a.Command == CmdUnbanDev {
			banBox = "DeviceBan"
		}
		var kb KeyedBan
		ok, err := s.getKeyed(ctx, fMod, banBox, a.TargetKey, &kb, func() string { return kb.Key })
		if err != nil {
			return "", err
		}
		if ok && kb.Active {
			kb.Active = false
			if err := s.put(ctx, fMod, banBox, kb.ID, &kb, nil); err != nil {
				return "", err
			}
		}
		return "ban lifted", nil
	case CmdApproveDev:
		t, err := s.loadAccount(ctx, a.Target)
		if err != nil {
			return "", err
		}
		if !t.HasRole(RoleDev) {
			t.Roles = append(t.Roles, RoleDev)
			t.DevApprovedMs = now
			if err := s.put(ctx, fAccounts, "Account", t.ID, t, nil); err != nil {
				return "", err
			}
		}
		return "developer approved", nil
	}
	return "", aerr(400, "bad_command", "unknown command %q", a.Command)
}

func (s *Service) activeWarnings(ctx context.Context, account int64) (int, error) {
	recs, err := s.st.List(ctx, fMod, "Warning")
	if err != nil {
		return 0, err
	}
	n := 0
	now := s.nowMs()
	for _, r := range recs {
		var w Warning
		if err := DecodeRecord(r.ID, r.Body, &w); err != nil {
			return 0, err
		}
		if w.Account == account && w.ExpiresMs > now {
			n++
		}
	}
	return n, nil
}

// ResumeActions finishes interrupted executions and expires overdue approvals. Call it at start-up.
func (s *Service) ResumeActions(ctx context.Context) (resumed int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.st.List(ctx, fMod, "ModAction")
	if err != nil {
		return 0, err
	}
	for _, r := range recs {
		var a ModAction
		if err := DecodeRecord(r.ID, r.Body, &a); err != nil {
			return resumed, err
		}
		switch a.State {
		case StateExecuting:
			if err := s.execute(ctx, &a); err != nil {
				return resumed, err
			}
			resumed++
		case StatePending:
			if s.nowMs() >= a.ExpiresMs {
				if err := s.expire(ctx, &a); err != nil {
					return resumed, err
				}
			}
		}
	}
	return resumed, nil
}

func (s *Service) expire(ctx context.Context, a *ModAction) error {
	a.State = StateExpired
	a.DecidedMs = s.nowMs()
	if err := s.putAction(ctx, a); err != nil {
		return err
	}
	return s.auditFixed(ctx, modAuditID(a.ID, 1), 0, "mod.expire", s.subject(a), a.ID, "approval window passed; nothing was executed")
}

// ---- deciding

// Decision is the owner's answer to a queued action.
type Decision struct {
	Verdict string // approve | deny | modify
	Note    string
	Modify  *Modification
}

// Modification downgrades a queued action (SPEC §5.3 step 4). It can only make the action weaker.
type Modification struct {
	Command     string // a weaker command (see downgrades)
	Account     int64  // required when a device ban is downgraded to an account command
	DurationSec int64  // shorter duration; 0 = keep
}

// downgrades lists the weaker commands each command may be changed into.
var downgrades = map[string][]string{
	CmdDeviceBan: {CmdBan, CmdKick, CmdWarn},
	CmdBan:       {CmdKick, CmdWarn},
	CmdKick:      {CmdWarn},
}

// Decide approves, denies or modifies a pending action. Only the owner can, never the requester.
func (s *Service) Decide(ctx context.Context, actor *Account, sess *Session, id int64, d Decision) (*ModAction, error) {
	if sess == nil || sess.Step != StepOK {
		return nil, aerr(403, "2fa_required", "finish signing in first")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.loadAccount(ctx, actor.ID)
	if err != nil {
		return nil, errUnauthorized
	}
	if !cur.Can(CapApprovalsDecide) {
		return nil, errForbidden
	}
	a, err := s.loadAction(ctx, id)
	if err != nil {
		return nil, err
	}
	if a.State != StatePending {
		return nil, aerr(409, "not_pending", "this action is %s", a.State)
	}
	if a.Actor == cur.ID {
		return nil, aerr(403, "own_action", "you cannot decide your own request")
	}
	if s.nowMs() >= a.ExpiresMs {
		if err := s.expire(ctx, a); err != nil {
			return nil, err
		}
		return nil, aerr(409, "expired", "the approval window passed; nothing was executed")
	}
	if err := s.ensureRequestAudit(ctx, a); err != nil {
		return nil, err
	}
	note := d.Note
	if len(note) > 500 {
		note = note[:500]
	}
	if d.Verdict == "deny" {
		a.State, a.DecidedBy, a.DecidedMs, a.DecisionNote = StateDenied, cur.ID, s.nowMs(), note
		if err := s.putAction(ctx, a); err != nil {
			return nil, err
		}
		return a, s.auditFixed(ctx, modAuditID(a.ID, 1), cur.ID, "mod.deny", s.subject(a), a.ID, note)
	}
	if d.Verdict != "approve" && d.Verdict != "modify" {
		return nil, aerr(400, "bad_verdict", "verdict must be approve, deny or modify")
	}
	req, err := s.loadAccount(ctx, a.Actor)
	if err != nil {
		return nil, err
	}
	if d.Verdict == "modify" {
		if err := s.applyModification(ctx, a, d.Modify); err != nil {
			return nil, err
		}
	}
	if err := s.validate(ctx, req, a, ""); err != nil {
		if ae, ok := err.(*APIError); ok {
			// The world changed since the request (target promoted, already banned, requester demoted ...).
			a.State, a.DecidedBy, a.DecidedMs, a.Outcome = StateInvalid, cur.ID, s.nowMs(), ae.Code
			if perr := s.putAction(ctx, a); perr != nil {
				return nil, perr
			}
			_ = s.auditFixed(ctx, modAuditID(a.ID, 1), cur.ID, "mod.invalid", s.subject(a), a.ID, ae.Code+": "+ae.Message)
			return a, aerr(409, "stale_action", "the action is no longer valid (%s); nothing was executed", ae.Code)
		}
		return nil, err
	}
	a.DecidedBy, a.DecidedMs, a.DecisionNote = cur.ID, s.nowMs(), note
	a.Modified = d.Verdict == "modify"
	detail := "approved"
	if a.Modified {
		detail = "approved with modification: " + a.Command
	}
	if err := s.auditFixed(ctx, modAuditID(a.ID, 1), cur.ID, "mod.approve", s.subject(a), a.ID, detail); err != nil {
		return nil, err
	}
	if err := s.execute(ctx, a); err != nil {
		return nil, err
	}
	return a, nil
}

func (s *Service) applyModification(ctx context.Context, a *ModAction, m *Modification) error {
	if m == nil {
		return aerr(400, "bad_modification", "modify needs a modification")
	}
	if m.Command != "" && m.Command != a.Command {
		if !contains(downgrades[a.Command], m.Command) {
			return aerr(400, "not_a_downgrade", "%s can only be changed to one of %v", a.Command, downgrades[a.Command])
		}
		if cmdKind(m.Command) == "account" && a.TargetKind != "account" {
			if m.Account == 0 {
				return aerr(400, "bad_modification", "name the account the weaker command applies to")
			}
			assoc, err := s.seenAccounts(ctx, "DeviceSeen", a.TargetKey)
			if err != nil {
				return err
			}
			found := false
			for _, id := range assoc {
				if id == m.Account {
					found = true
				}
			}
			if !found {
				return aerr(400, "bad_modification", "that account is not associated with the device")
			}
			a.Target = m.Account
			a.TargetKind, a.TargetKey = "account", ""
		}
		a.Command = m.Command
		if m.Command == CmdWarn || m.Command == CmdKick {
			a.DurationMs, a.UntilMs = 0, 0
		}
	}
	if m.DurationSec != 0 {
		if m.DurationSec < 0 {
			return aerr(400, "bad_modification", "duration must be positive")
		}
		ms := m.DurationSec * 1000
		if a.DurationMs != 0 && ms >= a.DurationMs {
			return aerr(400, "not_a_downgrade", "the new duration must be shorter than the requested one")
		}
		a.DurationMs = ms
	}
	if m.Command == "" && m.DurationSec == 0 {
		return aerr(400, "bad_modification", "nothing to modify")
	}
	return nil
}

// CancelAction lets the requester withdraw a pending action.
func (s *Service) CancelAction(ctx context.Context, actor *Account, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadAction(ctx, id)
	if err != nil || a.Actor != actor.ID {
		return errNotFound
	}
	if a.State != StatePending {
		return aerr(409, "not_pending", "this action is %s", a.State)
	}
	a.State, a.DecidedMs = StateCancelled, s.nowMs()
	if err := s.putAction(ctx, a); err != nil {
		return err
	}
	return s.auditFixed(ctx, modAuditID(a.ID, 1), actor.ID, "mod.cancel", s.subject(a), a.ID, "withdrawn by requester")
}

// Actions lists moderation actions: the owner sees all, an admin sees their own.
func (s *Service) Actions(ctx context.Context, viewer *Account, onlyPending bool) ([]ModAction, error) {
	if !viewer.Can(CapAuditOwn) {
		return nil, errForbidden
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.st.List(ctx, fMod, "ModAction")
	if err != nil {
		return nil, err
	}
	var out []ModAction
	for _, r := range recs {
		var a ModAction
		if err := DecodeRecord(r.ID, r.Body, &a); err != nil {
			return nil, err
		}
		if a.State == StatePending && s.nowMs() >= a.ExpiresMs {
			if err := s.expire(ctx, &a); err != nil {
				return nil, err
			}
		}
		if !viewer.HasRole(RoleOwner) && a.Actor != viewer.ID {
			continue
		}
		if onlyPending && a.State != StatePending {
			continue
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// ---- staff management (owner only)

// GrantAdmin makes an account an admin.
func (s *Service) GrantAdmin(ctx context.Context, actor *Account, sess *Session, target int64) error {
	return s.setAdmin(ctx, actor, sess, target, true)
}

// RevokeAdmin removes the admin role. The target's sessions end.
func (s *Service) RevokeAdmin(ctx context.Context, actor *Account, sess *Session, target int64) error {
	return s.setAdmin(ctx, actor, sess, target, false)
}

func (s *Service) setAdmin(ctx context.Context, actor *Account, sess *Session, target int64, grant bool) error {
	if !actor.Can(CapAdminManage) {
		return errForbidden
	}
	if sess == nil || sess.Step != StepOK {
		return aerr(403, "2fa_required", "finish signing in first")
	}
	if err := s.RequireFresh2FA(sess); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.loadAccount(ctx, target)
	if err != nil {
		return err
	}
	if t.HasRole(RoleOwner) {
		return aerr(403, "target_is_owner", "the owner role cannot be changed here")
	}
	if grant == t.HasRole(RoleAdmin) {
		return aerr(409, "no_change", "nothing to change")
	}
	if grant {
		t.Roles = append(t.Roles, RoleAdmin)
	} else {
		t.Roles = without(t.Roles, RoleAdmin)
	}
	t.SessionEpoch++ // privileges changed: old sessions are no longer valid
	if err := s.put(ctx, fAccounts, "Account", t.ID, t, nil); err != nil {
		return err
	}
	kind := "admin.revoke"
	if grant {
		kind = "admin.grant"
	}
	return s.audit(ctx, actor.ID, kind, "account:"+itoa(t.ID), 0, "")
}

// SetAdminSuspended suspends or restores an admin (owner only).
func (s *Service) SetAdminSuspended(ctx context.Context, actor *Account, sess *Session, target int64, suspended bool) error {
	if !actor.Can(CapAdminManage) {
		return errForbidden
	}
	if sess == nil || sess.Step != StepOK {
		return aerr(403, "2fa_required", "finish signing in first")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.loadAccount(ctx, target)
	if err != nil {
		return err
	}
	if !t.HasRole(RoleAdmin) || t.HasRole(RoleOwner) {
		return aerr(409, "not_an_admin", "that account is not an admin")
	}
	if suspended {
		t.Status = StatusSuspended
		t.SessionEpoch++
	} else if t.Status == StatusSuspended {
		t.Status = StatusActive
	}
	if err := s.put(ctx, fAccounts, "Account", t.ID, t, nil); err != nil {
		return err
	}
	return s.audit(ctx, actor.ID, "admin.suspend", "account:"+itoa(t.ID), 0, map[bool]string{true: "suspended", false: "restored"}[suspended])
}
