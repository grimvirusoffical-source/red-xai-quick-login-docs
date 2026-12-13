package racore

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

// teamEnv builds a team of 10 seats with the dev as slot-1 team-admin and `n` extra members.
func teamEnv(t *testing.T, n int) (*env, *Account, *Session, *Team, []*Account) {
	e := newEnv(t)
	dev, sess := e.dev("lead@example.com")
	team, err := e.svc.CreateTeam(e.ctx, dev, "Acme", 10)
	e.must(err)
	var members []*Account
	for i := 0; i < n; i++ {
		m := e.join(dev, sess, e.user(fmt.Sprintf("m%d@example.com", i)), SeatDeveloper)
		members = append(members, m)
	}
	team, _ = e.svc.Team(e.ctx, team.ID)
	return e, dev, sess, team, members
}

func TestNewTeamFillsFreelyToTen(t *testing.T) {
	e, _, _, team, _ := teamEnv(t, 9)
	if len(team.Seats) != 10 || len(team.RecentChangesMs) != 0 {
		t.Fatalf("seats=%d changes=%v", len(team.Seats), team.RecentChangesMs)
	}
	for _, s := range team.Seats {
		if s.Account == 0 {
			t.Fatal("empty slot after filling")
		}
	}
	_ = e
}

func TestWeeklyLimitPerSeat(t *testing.T) {
	e, dev, sess, team, ms := teamEnv(t, 3)
	e.fresh(sess)
	// remove member in slot 2: one change
	r, err := e.svc.ChangeSeat(e.ctx, dev, sess, team.ID, SeatOp{Slot: 2}, false)
	e.must(err)
	if !r.Counted || r.Kind != "remove" {
		t.Fatalf("%+v", r)
	}
	// the seat route never seats a new person (QA B1); the vacated slot fills through an accepted invite, free
	nu := e.user("new@example.com")
	_, err = e.svc.ChangeSeat(e.ctx, dev, sess, team.ID, SeatOp{Slot: 2, Account: nu.ID, Role: SeatDeveloper}, false)
	wantCode(t, err, 409, "invite_required")
	_, err = e.svc.ChangeSeat(e.ctx, dev, sess, team.ID, SeatOp{Slot: 3, Account: nu.ID, Role: SeatDeveloper}, false)
	wantCode(t, err, 409, "invite_required") // replace
	nu = e.join(dev, sess, nu, SeatDeveloper)
	tm, _ := e.svc.Team(e.ctx, team.ID)
	if tm.Seats[1].Account != nu.ID || len(tm.RecentChangesMs) != 1 {
		t.Fatalf("invite did not fill slot 2 for free: %+v %v", tm.Seats[1], tm.RecentChangesMs)
	}
	// changing the same seat again within a week: refused by the per-seat rule
	_, err = e.svc.ChangeSeat(e.ctx, dev, sess, team.ID, SeatOp{Slot: 2}, false)
	wantCode(t, err, 429, "seat_changed_recently")
	// 7 days minus a second later: still refused. 7 days later: allowed.
	e.clk.Advance(SeatWindow - 5*time.Minute) // (the invite and step-ups above took ~2 minutes of clock)
	e.fresh(sess)
	_, err = e.svc.ChangeSeat(e.ctx, dev, sess, team.ID, SeatOp{Slot: 2}, false)
	wantCode(t, err, 429, "seat_changed_recently")
	e.clk.Advance(5 * time.Minute)
	e.fresh(sess)
	_, err = e.svc.ChangeSeat(e.ctx, dev, sess, team.ID, SeatOp{Slot: 2}, false)
	e.must(err)
	_ = ms
}

func TestTeamCapTwoPerWeek(t *testing.T) {
	e, dev, sess, team, _ := teamEnv(t, 5)
	e.fresh(sess)
	for slot := int64(2); slot <= 3; slot++ {
		_, err := e.svc.ChangeSeat(e.ctx, dev, sess, team.ID, SeatOp{Slot: slot}, false)
		e.must(err)
	}
	// a third change by a *different* seat is refused by the team cap
	_, err := e.svc.ChangeSeat(e.ctx, dev, sess, team.ID, SeatOp{Slot: 4}, false)
	wantCode(t, err, 429, "team_change_cap")
	if err.(*APIError).RetryAfter <= 0 {
		t.Fatal("no retry-after")
	}
	// but filling empty slots (by an accepted invite) is still free
	e.join(dev, sess, e.user("new@example.com"), SeatViewer)
	// after a week the cap frees up
	e.clk.Advance(SeatWindow + time.Minute)
	e.fresh(sess)
	_, err = e.svc.ChangeSeat(e.ctx, dev, sess, team.ID, SeatOp{Slot: 4}, false)
	e.must(err)
	ctxInfo, _ := e.svc.Team(e.ctx, team.ID)
	if n := len(ctxInfo.RecentChangesMs); n != 1 {
		t.Fatalf("log not pruned: %d", n)
	}
}

func TestRolling7DayCapIsNotAFixedWindow(t *testing.T) {
	// Two changes at day 0 and day 6 and a third at day 7.5 must be refused: the day-6 change is
	// still in the rolling window and the day-0 one has aged out, leaving only one... so the third is
	// allowed; a fourth right after is refused. This checks the rolling behaviour at the boundary.
	e, dev, sess, team, _ := teamEnv(t, 6)
	e.fresh(sess)
	_, err := e.svc.ChangeSeat(e.ctx, dev, sess, team.ID, SeatOp{Slot: 2}, false)
	e.must(err)
	e.clk.Advance(6 * 24 * time.Hour)
	e.fresh(sess)
	_, err = e.svc.ChangeSeat(e.ctx, dev, sess, team.ID, SeatOp{Slot: 3}, false)
	e.must(err)
	_, err = e.svc.ChangeSeat(e.ctx, dev, sess, team.ID, SeatOp{Slot: 4}, false)
	wantCode(t, err, 429, "team_change_cap")
	e.clk.Advance(36 * time.Hour) // day 7.5: day-0 change aged out
	e.fresh(sess)
	_, err = e.svc.ChangeSeat(e.ctx, dev, sess, team.ID, SeatOp{Slot: 4}, false)
	e.must(err)
	_, err = e.svc.ChangeSeat(e.ctx, dev, sess, team.ID, SeatOp{Slot: 5}, false)
	wantCode(t, err, 429, "team_change_cap")
}

func TestSeatChangeNeedsFresh2FA(t *testing.T) {
	e, dev, sess, team, _ := teamEnv(t, 2)
	e.clk.Advance(10 * time.Minute)
	_, err := e.svc.ChangeSeat(e.ctx, dev, sess, team.ID, SeatOp{Slot: 2}, false)
	wantCode(t, err, 403, "step_up_required")
	_, err = e.svc.ChangeSeat(e.ctx, dev, nil, team.ID, SeatOp{Slot: 2}, false)
	wantCode(t, err, 403, "2fa_required")
}

func TestConcurrentSeatChangesCannotBothPass(t *testing.T) {
	e, dev, sess, team, _ := teamEnv(t, 9)
	e.fresh(sess)
	var wg sync.WaitGroup
	var mu sync.Mutex
	passed := 0
	for slot := int64(2); slot <= 10; slot++ {
		for rep := 0; rep < 12; rep++ { // 108 goroutines
			wg.Add(1)
			go func(slot int64) {
				defer wg.Done()
				if _, err := e.svc.ChangeSeat(e.ctx, dev, sess, team.ID, SeatOp{Slot: slot}, false); err == nil {
					mu.Lock()
					passed++
					mu.Unlock()
				}
			}(slot)
		}
	}
	wg.Wait()
	if passed != 2 {
		t.Fatalf("%d seat changes passed, want exactly the cap of 2", passed)
	}
	tm, _ := e.svc.Team(e.ctx, team.ID)
	empty := 0
	for _, s := range tm.Seats {
		if s.Account == 0 {
			empty++
		}
	}
	if empty != 2 || len(tm.RecentChangesMs) != 2 {
		t.Fatalf("empty=%d log=%d", empty, len(tm.RecentChangesMs))
	}
}

func TestOwnerOverrideIsAudited(t *testing.T) {
	e, dev, sess, team, _ := teamEnv(t, 5)
	owner, osess := e.owner()
	e.fresh(sess)
	for slot := int64(2); slot <= 3; slot++ {
		_, err := e.svc.ChangeSeat(e.ctx, dev, sess, team.ID, SeatOp{Slot: slot}, false)
		e.must(err)
	}
	// the dev cannot use override
	_, err := e.svc.ChangeSeat(e.ctx, dev, sess, team.ID, SeatOp{Slot: 4}, true)
	wantCode(t, err, 403, "forbidden")
	_, err = e.svc.ChangeSeat(e.ctx, owner, osess, team.ID, SeatOp{Slot: 4}, true)
	e.must(err)
	log, err := e.svc.AuditLog(e.ctx, owner)
	e.must(err)
	found := false
	for _, a := range log {
		if a.Kind == "seat.remove" && a.Actor == owner.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("override not in audit log")
	}
}

func TestSeatRules(t *testing.T) {
	e, dev, sess, team, ms := teamEnv(t, 2)
	e.fresh(sess)
	// outsiders: dev of another team gets a 404, plain member gets 403
	other, osess := e.dev("other@example.com")
	_, err := e.svc.ChangeSeat(e.ctx, other, osess, team.ID, SeatOp{Slot: 2}, false)
	wantCode(t, err, 404, "not_found")
	mem := e.grant(ms[0], RoleDev)
	_, err = e.svc.ChangeSeat(e.ctx, mem, sess, team.ID, SeatOp{Slot: 3}, false)
	wantCode(t, err, 403, "forbidden")
	// last team-admin cannot be removed or demoted
	_, err = e.svc.ChangeSeat(e.ctx, dev, sess, team.ID, SeatOp{Slot: 1}, false)
	wantCode(t, err, 409, "last_team_admin")
	_, err = e.svc.ChangeSeat(e.ctx, dev, sess, team.ID, SeatOp{Slot: 1, Account: dev.ID, Role: SeatViewer}, false)
	wantCode(t, err, 409, "last_team_admin")
	// bad inputs
	_, err = e.svc.ChangeSeat(e.ctx, dev, sess, team.ID, SeatOp{Slot: 11, Account: ms[0].ID, Role: SeatViewer}, false)
	wantCode(t, err, 400, "bad_slot")
	// the retired fill path answers invite_required before it looks at the account (QA N3): an account on
	// this team, one that does not exist, a free dev and a bad role all get the same answer
	for _, op := range []SeatOp{{Slot: 4, Account: ms[0].ID, Role: SeatViewer}, {Slot: 4, Account: 9999, Role: SeatViewer},
		{Slot: 4, Account: other.ID, Role: SeatViewer}, {Slot: 5, Account: e.user("z@example.com").ID, Role: "boss"}} {
		_, err = e.svc.ChangeSeat(e.ctx, dev, sess, team.ID, op, false)
		wantCode(t, err, 409, "invite_required")
	}
	// a bad role for the current occupant is still a bad role
	_, err = e.svc.ChangeSeat(e.ctx, dev, sess, team.ID, SeatOp{Slot: 3, Account: ms[1].ID, Role: "boss"}, false)
	wantCode(t, err, 400, "bad_role")
	// role-only change is free
	r, err := e.svc.ChangeSeat(e.ctx, dev, sess, team.ID, SeatOp{Slot: 3, Account: ms[1].ID, Role: SeatViewer}, false)
	e.must(err)
	if r.Counted {
		t.Fatal("role change counted")
	}
	// a second team for someone already on a team is refused
	_, err = e.svc.CreateTeam(e.ctx, dev, "Again", 1)
	wantCode(t, err, 409, "already_on_team")
	_, err = e.svc.CreateTeam(e.ctx, e.user("plain@example.com"), "Nope", 1)
	wantCode(t, err, 403, "forbidden")
}

func TestSeatChangesSurviveRestartOfService(t *testing.T) {
	// The limit lives in the stored record, not in memory: a fresh Service over the same store sees it.
	e, dev, sess, team, _ := teamEnv(t, 4)
	e.fresh(sess)
	for slot := int64(2); slot <= 3; slot++ {
		_, err := e.svc.ChangeSeat(e.ctx, dev, sess, team.ID, SeatOp{Slot: slot}, false)
		e.must(err)
	}
	svc2, err := New(Config{Store: e.st, Clock: e.clk.Now, Argon: TestArgon, Secret: []byte("0123456789abcdef0123456789abcdef"), IPSalt: []byte("test-ip-salt-0123456789")})
	e.must(err)
	_, err = svc2.ChangeSeat(e.ctx, dev, sess, team.ID, SeatOp{Slot: 4}, false)
	wantCode(t, err, 429, "team_change_cap")
}
