package racore

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"rottenapple/services"
)

// Seat roles (SPEC §3.1).
const (
	SeatTeamAdmin = "team-admin"
	SeatDeveloper = "developer"
	SeatViewer    = "viewer"
)

func validSeatRole(r string) bool {
	return r == SeatTeamAdmin || r == SeatDeveloper || r == SeatViewer
}

// CreateTeam creates a team for a dev, with the creator in slot 1 as team-admin and every other
// slot empty. One account can sit on at most one team.
func (s *Service) CreateTeam(ctx context.Context, actor *Account, name string, seatsMax int) (*Team, error) {
	if !(actor.HasRole(RoleDev) || actor.HasRole(RoleOwner)) {
		return nil, errForbidden
	}
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 80 {
		return nil, aerr(400, "bad_name", "team name must be 1 to 80 characters")
	}
	if seatsMax == 0 {
		seatsMax = 1
	}
	if seatsMax < 1 || seatsMax > MaxSeats {
		return nil, aerr(400, "bad_seats", "a team has 1 to %d seats", MaxSeats)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, err := s.teamOfLocked(ctx, actor.ID); err != nil {
		return nil, err
	} else if t != nil {
		return nil, aerr(409, "already_on_team", "this account is already on a team")
	}
	id, err := s.nextID(ctx, fStore, "team")
	if err != nil {
		return nil, err
	}
	kind := "team"
	if seatsMax == 1 {
		kind = "individual"
	}
	t := &Team{ID: id, Name: name, Kind: kind, SeatsMax: seatsMax, OwnerAccount: actor.ID, Status: "active", CreatedMs: s.nowMs(),
		ManualUnlocks: []string{}, RecentChangesMs: []int64{}}
	// The certificate TeamID (rxalink.go): a team gets its rxt_ id now; an individual account takes its owner's
	// Red-XAI Accounts sub, now if linked, otherwise when the owner is linked.
	if kind == "team" {
		if t.CertTeamID, err = newCentralTeamID(); err != nil {
			return nil, err
		}
	} else if owner, err := s.loadAccount(ctx, actor.ID); err == nil && owner.RxaSub != "" {
		t.CertTeamID = owner.RxaSub
	}
	if t.CertTeamID != "" { // QA L2: the subject-critical id is in the owner audit chain before the team is written
		if err := s.ownerAuditLocked(ctx, 0, SourceAuto, "team.cert_id", "team:"+itoa(id), "", "certificate TeamID assigned at creation",
			fmt.Sprintf("team %d (%s, owner account %d): certificate TeamID %s", id, kind, actor.ID, t.CertTeamID)); err != nil {
			return nil, err
		}
	}
	for i := 1; i <= seatsMax; i++ {
		seat := Seat{ID: int64(i), Role: SeatViewer}
		if i == 1 {
			seat.Account = actor.ID
			seat.Role = SeatTeamAdmin
		}
		t.Seats = append(t.Seats, seat)
	}
	if err := s.put(ctx, fStore, "Team", id, t, nil); err != nil {
		return nil, err
	}
	return t, nil
}

// Team loads a team.
func (s *Service) Team(ctx context.Context, id int64) (*Team, error) {
	var t Team
	ok, err := s.get(ctx, fStore, "Team", id, &t)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errNotFound
	}
	return &t, nil
}

func (s *Service) teamOfLocked(ctx context.Context, account int64) (*Team, error) {
	recs, err := s.st.List(ctx, fStore, "Team")
	if err != nil {
		return nil, err
	}
	for _, r := range recs {
		var t Team
		if err := DecodeRecord(r.ID, r.Body, &t); err != nil {
			return nil, err
		}
		if t.seatOf(account) != nil {
			return &t, nil
		}
	}
	return nil, nil
}

// TeamOf returns the team the account sits on, or errNotFound.
func (s *Service) TeamOf(ctx context.Context, account int64) (*Team, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.teamOfLocked(ctx, account)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, errNotFound
	}
	return t, nil
}

func (t *Team) seatOf(account int64) *Seat {
	if account == 0 {
		return nil
	}
	for i := range t.Seats {
		if t.Seats[i].Account == account {
			return &t.Seats[i]
		}
	}
	return nil
}

// Unlocked is the set of services the team has unlocked: its level's services plus manual unlocks.
func (t *Team) Unlocked() services.Set {
	set := services.ForLevel(t.Level)
	for _, id := range t.ManualUnlocks {
		if services.Valid(id) {
			set[id] = struct{}{}
		}
	}
	return set
}

// changesInWindow returns the team's seat changes inside the rolling week ending now.
func (t *Team) changesInWindow(now time.Time) []int64 {
	cut := now.Add(-SeatWindow).UnixMilli()
	var out []int64
	for _, ms := range t.RecentChangesMs {
		if ms > cut {
			out = append(out, ms)
		}
	}
	return out
}

// SeatOp is one seat operation.
type SeatOp struct {
	Slot    int64  // 1..SeatsMax
	Account int64  // account to put in the slot; 0 = remove
	Role    string // seat role when assigning
}

// SeatResult says what a seat operation did.
type SeatResult struct {
	Team    *Team
	Counted bool // whether it counted as a seat change
	Kind    string
}

// ChangeSeat applies one seat operation under the weekly limits (SPEC §5.4, D6).
//
//   - People join a team only by accepting an invite (AcceptInvite: verified Red-XAI Accounts email, 13+,
//     their own consent, Didit ID verification for admin and developer seats). This route never seats a new
//     account (QA B1/B7: it used to, skipping every one of those checks); filling and replacing answer
//     409 invite_required. Accepting an invite into an empty slot is free.
//   - Removing a member is a "change". A change needs
//     (a) the slot not to have changed in the last 7 days and (b) fewer than TeamChangeCap changes
//     by the team in the last 7 days. It also needs a fresh 2FA step-up.
//   - Changing only the role of the occupant is not a change of seat holder; it is not counted. Raising a
//     member to developer or team-admin needs a fresh 2FA step-up and the same eligibility as accepting an
//     invite for that role (seatEligibleLocked).
//   - The team owner's seat (Team.OwnerAccount) can only be changed by the owner, or by a store owner with
//     override (QA B2). The owner always keeps a team-admin seat; a store-owner override that removes or
//     demotes them hands ownership to the next team admin.
//   - Owner may override both limits; the override is audited.
//   - The last team-admin cannot be removed or demoted, not even with a store-owner override (QA N2).
//
// The whole team record (seats and the change log) is one RedX write, so two concurrent calls
// cannot both pass the limit; ra-core's mutex makes the read-check-write sequence one critical section.
func (s *Service) ChangeSeat(ctx context.Context, actor *Account, sess *Session, teamID int64, op SeatOp, override bool) (*SeatResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.Team(ctx, teamID)
	if err != nil {
		return nil, err
	}
	isOwner := actor.HasRole(RoleOwner)
	mySeat := t.seatOf(actor.ID)
	if !isOwner && !(actor.HasRole(RoleDev) && mySeat != nil && mySeat.Role == SeatTeamAdmin) {
		// Not a member of this team: do not reveal that it exists.
		if mySeat == nil {
			return nil, errNotFound
		}
		return nil, errForbidden
	}
	if override && !isOwner {
		return nil, errForbidden
	}
	if op.Slot < 1 || op.Slot > int64(len(t.Seats)) {
		return nil, aerr(400, "bad_slot", "slot must be between 1 and %d", len(t.Seats))
	}
	slot := &t.Seats[op.Slot-1]
	ownerSlot := t.OwnerAccount != 0 && slot.Account == t.OwnerAccount
	if ownerSlot && actor.ID != t.OwnerAccount && !(isOwner && override) {
		return nil, aerr(403, "team_owner_protected", "only the team owner can change the owner's seat")
	}
	if op.Account != 0 && op.Account != slot.Account {
		// QA N3: the retired fill/replace path answers before looking at the account, so it cannot be used
		// to find out which account ids exist or are on another team.
		return nil, aerr(409, "invite_required", "people join a team by accepting an invite: invite them by their Red-XAI Accounts email on the Dev page (Team > Invite)%s",
			map[bool]string{true: "; to replace someone, empty their seat first", false: ""}[slot.Account != 0])
	}
	var target *Account
	if op.Account != 0 {
		if !validSeatRole(op.Role) {
			return nil, aerr(400, "bad_role", "role must be team-admin, developer or viewer")
		}
		target, err = s.loadAccount(ctx, op.Account)
		if err != nil {
			return nil, aerr(404, "no_such_account", "no such account")
		}
		if s.effectiveStatus(target) != StatusActive {
			return nil, aerr(409, "account_not_active", "that account is not active")
		}
		if other, err := s.teamOfLocked(ctx, op.Account); err != nil {
			return nil, err
		} else if other != nil && other.ID != t.ID {
			return nil, aerr(409, "already_on_team", "that account is already on another team")
		}
		if existing := t.seatOf(op.Account); existing != nil && existing.ID != slot.ID {
			return nil, aerr(409, "already_on_team", "that account already has a seat on this team")
		}
	}

	now := s.now()
	nowMs := now.UnixMilli()
	res := &SeatResult{}
	switch {
	case slot.Account == 0 && op.Account == 0:
		return nil, aerr(409, "slot_empty", "that slot is already empty")
	case slot.Account == 0:
		res.Kind = "fill"
	case slot.Account == op.Account:
		res.Kind = "role"
		if op.Role == slot.Role {
			return nil, aerr(409, "no_change", "nothing to change")
		}
	case op.Account == 0:
		res.Kind = "remove"
	default:
		res.Kind = "replace"
	}

	if res.Kind == "remove" || res.Kind == "replace" || (res.Kind == "role" && slot.Role == SeatTeamAdmin) {
		// would the team be left without an admin?
		admins := 0
		for _, st := range t.Seats {
			if st.Account != 0 && st.Role == SeatTeamAdmin {
				admins++
			}
		}
		losing := false
		switch res.Kind {
		case "remove":
			losing = slot.Role == SeatTeamAdmin
		case "replace", "role":
			losing = slot.Role == SeatTeamAdmin && op.Role != SeatTeamAdmin
		}
		if losing && admins <= 1 {
			// not even with a store-owner override: a team is never left without an admin and owner (QA N2)
			return nil, aerr(409, "last_team_admin", "a team needs at least one team admin: make another member an admin first")
		}
	}

	switch res.Kind {
	case "fill", "replace":
		return nil, aerr(409, "invite_required", "people join a team by accepting an invite") // unreachable: refused above
	case "role":
		if ownerSlot && op.Role != SeatTeamAdmin && !(isOwner && override) {
			return nil, aerr(409, "owner_seat", "the team owner always holds an admin seat")
		}
		if seatRank(op.Role) > seatRank(slot.Role) {
			if err := s.RequireFresh2FA(sess); err != nil {
				return nil, err
			}
			if err := s.seatEligibleLocked(target, op.Role); err != nil {
				return nil, err
			}
		}
	case "remove":
		if ownerSlot && !(isOwner && override) {
			return nil, aerr(409, "owner_seat", "the team owner cannot leave their own team")
		}
	}

	if res.Kind == "remove" || res.Kind == "replace" {
		res.Counted = true
		if !override {
			if err := s.RequireFresh2FA(sess); err != nil {
				return nil, err
			}
			if slot.ChangedAtMs != 0 && now.Sub(time.UnixMilli(slot.ChangedAtMs)) < SeatWindow {
				next := time.UnixMilli(slot.ChangedAtMs).Add(SeatWindow)
				e := aerr(429, "seat_changed_recently", "this seat changed in the last 7 days; try again after %s", next.UTC().Format(time.RFC3339))
				e.RetryAfter = int(next.Sub(now).Seconds()) + 1
				return nil, e
			}
			recent := t.changesInWindow(now)
			if len(recent) >= s.cfg.TeamChangeCap {
				sort.Slice(recent, func(i, j int) bool { return recent[i] < recent[j] })
				next := time.UnixMilli(recent[len(recent)-s.cfg.TeamChangeCap]).Add(SeatWindow)
				e := aerr(429, "team_change_cap", "this team already made %d seat changes in the last 7 days; try again after %s", s.cfg.TeamChangeCap, next.UTC().Format(time.RFC3339))
				e.RetryAfter = int(next.Sub(now).Seconds()) + 1
				return nil, e
			}
		}
	}

	switch res.Kind {
	case "role":
		slot.Role = op.Role
	case "remove":
		slot.Account, slot.Role, slot.ChangedAtMs = 0, SeatViewer, nowMs
	}
	ownerMoved := false
	if ownerSlot && (slot.Account != t.OwnerAccount || slot.Role != SeatTeamAdmin) {
		// only reachable with a store-owner override: keep Team.OwnerAccount on an admin seat
		t.OwnerAccount, ownerMoved = 0, true
		for _, st := range t.Seats {
			if st.Account != 0 && st.Role == SeatTeamAdmin {
				t.OwnerAccount = st.Account
				break
			}
		}
	}
	// QA L3: an individual developer account's certificate TeamID is its owner's Red-XAI Accounts id, so when a
	// store-owner override moves the owner seat it follows the new owner (refused if that owner is not linked),
	// or is cleared while the account has no owner (assigned again from the next owner's id).
	if ownerMoved && t.Kind == "individual" && t.CertTeamID != "" {
		newID := ""
		if t.OwnerAccount != 0 {
			no, err := s.loadAccount(ctx, t.OwnerAccount)
			if err != nil {
				return nil, err
			}
			if !ValidRxaSub(no.RxaSub) {
				return nil, aerr(409, "rxa_link_required", "the new owner of this individual developer account is not linked to Red-XAI Accounts, so the account's certificate TeamID cannot follow; link that account first")
			}
			newID = no.RxaSub
		}
		if newID != t.CertTeamID {
			if err := s.ownerAuditLocked(ctx, actor.ID, SourceOwner, "team.cert_id", "team:"+itoa(t.ID), "", "owner seat moved by store-owner override",
				fmt.Sprintf("individual developer account %d: certificate TeamID %s -> %q (owner account %d)", t.ID, t.CertTeamID, newID, t.OwnerAccount)); err != nil {
				return nil, err
			}
			t.CertTeamID = newID
		}
	}
	// prune the log, then record this change
	t.RecentChangesMs = t.changesInWindow(now)
	if t.RecentChangesMs == nil {
		t.RecentChangesMs = []int64{}
	}
	if res.Counted {
		t.RecentChangesMs = append(t.RecentChangesMs, nowMs)
	}
	if err := s.put(ctx, fStore, "Team", t.ID, t, nil); err != nil {
		return nil, err
	}
	detail := res.Kind
	if override && res.Counted {
		detail += " (owner override)"
	}
	if ownerMoved {
		detail += " (team owner now account " + itoa(t.OwnerAccount) + ")"
	}
	if err := s.audit(ctx, actor.ID, "seat."+res.Kind, "team:"+itoa(t.ID), 0, detail+" slot "+itoa(op.Slot)+" account "+itoa(op.Account)); err != nil {
		s.cfg.Logf("audit write failed after seat change: %v", err)
	}
	res.Team = t
	return res, nil
}

// SetTeamLevel sets a team's unlock level (owner only; D-decision: admin fast-track is not wired).
func (s *Service) SetTeamLevel(ctx context.Context, actor *Account, teamID int64, level int, manual []string) (*Team, error) {
	if !actor.Can(CapSetLevel) {
		return nil, errForbidden
	}
	if level < 0 || level > 4 {
		return nil, aerr(400, "bad_level", "level must be 0 to 4")
	}
	for _, id := range manual {
		d, ok := services.Lookup(id)
		if !ok {
			return nil, aerr(400, "unknown_service", "unknown service %q", id)
		}
		if d.Level != 4 {
			return nil, aerr(400, "not_restricted", "%q is not a restricted service; unlock it by level", id)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.Team(ctx, teamID)
	if err != nil {
		return nil, err
	}
	t.Level = level
	t.ManualUnlocks = append([]string{}, manual...)
	sort.Strings(t.ManualUnlocks)
	if err := s.put(ctx, fStore, "Team", t.ID, t, nil); err != nil {
		return nil, err
	}
	if err := s.audit(ctx, actor.ID, "team.level", "team:"+itoa(t.ID), 0, "level "+itoa(int64(level))); err != nil {
		return nil, err
	}
	return t, nil
}
