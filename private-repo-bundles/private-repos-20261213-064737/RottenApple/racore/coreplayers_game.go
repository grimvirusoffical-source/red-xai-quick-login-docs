package racore

import (
	"context"
	"encoding/base64"
	"net/http"
	"regexp"
	"sort"
	"strconv"
)

// R25 / SPEC §9.7, beyond the profile: per-app achievements, leaderboards and cloud saves for the
// signed-in Red-XAI Account. Friends and presence are NOT built: they are a social graph with minors in
// it and need a moderation and safety decision first (NEEDS_JOSH).
//
// Rules:
//   - data is per (account, app bundle id); the app must be live in the catalog;
//   - achievements: keys like "first_win", at most 200 per app per account, unlocking is idempotent;
//   - leaderboards: higher score is better, the best score is kept; under-13 accounts may not post
//     (a leaderboard is public); the board shows only players with a visible profile (handle + avatar);
//   - cloud saves: at most 8 slots per app per account, 64 KiB each, private to the account; a save may
//     carry the version it replaces (ifVersion) and is refused with 409 on a mismatch;
//   - terminating an account deletes all of it (deleteCoreGameLocked).

const (
	MaxAchievementsPerApp = 200
	MaxSaveSlots          = 8
	MaxSaveBytes          = 64 << 10
)

var gameKeyRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,47}$`)

type CoreAchievement struct {
	ID         int64  `rx:",id"`
	Account    int64  `rx:"Account"`
	App        string `rx:"App"`
	Key        string `rx:"Key"`
	UnlockedMs int64  `rx:"UnlockedMs"`
}

type CoreScore struct {
	ID      int64  `rx:",id"`
	Account int64  `rx:"Account"`
	App     string `rx:"App"`
	Board   string `rx:"Board"`
	Score   int64  `rx:"Score"`
	Ms      int64  `rx:"Ms"`
}

type CoreSave struct {
	ID      int64  `rx:",id"`
	Account int64  `rx:"Account"`
	App     string `rx:"App"`
	Slot    string `rx:"Slot"`
	Data    string `rx:"Data"` // base64
	Version int64  `rx:"Version"`
	Ms      int64  `rx:"Ms"`
}

// LeaderRow is one public row of a leaderboard.
type LeaderRow struct {
	Rank   int    `json:"rank"`
	Handle string `json:"handle"`
	Avatar string `json:"avatar"`
	Score  int64  `json:"score"`
	Mine   bool   `json:"mine,omitempty"`
}

func gameID(kind string, account int64, app, key string) int64 {
	return hid(kind + "|" + strconv.FormatInt(account, 10) + "|" + app + "|" + key)
}

func (s *Service) liveAppByBundle(ctx context.Context, bundle string) error {
	all, err := s.allApps(ctx)
	if err != nil {
		return err
	}
	for i := range all {
		if all[i].AppID == bundle && all[i].LiveVersion != 0 && all[i].ModState == "" {
			return nil
		}
	}
	return aerr(404, "not_found", "no live app with that id")
}

func checkGameKey(what, k string) error {
	if !gameKeyRe.MatchString(k) {
		return aerr(400, "bad_"+what, what+" must be 1-48 lowercase letters, digits, _ . or -")
	}
	return nil
}

func (s *Service) listGame(ctx context.Context, box string, keep func(id int64, body interface{}) bool, mk func() interface{}) error {
	recs, err := s.st.List(ctx, fAccounts, box)
	if err != nil {
		return err
	}
	for _, r := range recs {
		v := mk()
		if err := DecodeRecord(r.ID, r.Body, v); err != nil {
			return err
		}
		if !keep(r.ID, v) {
			break
		}
	}
	return nil
}

// Achievements lists the account's unlocked achievements for an app.
func (s *Service) Achievements(ctx context.Context, a *Account, app string) ([]CoreAchievement, error) {
	out := []CoreAchievement{}
	err := s.listGame(ctx, "CoreAchievement", func(_ int64, v interface{}) bool {
		x := v.(*CoreAchievement)
		if x.Account == a.ID && x.App == app {
			out = append(out, *x)
		}
		return true
	}, func() interface{} { return &CoreAchievement{} })
	sort.Slice(out, func(i, j int) bool { return out[i].UnlockedMs < out[j].UnlockedMs })
	return out, err
}

// UnlockAchievement records an achievement once; unlocking again returns the first record.
func (s *Service) UnlockAchievement(ctx context.Context, a *Account, app, key string) (*CoreAchievement, bool, error) {
	if err := checkGameKey("achievement", key); err != nil {
		return nil, false, err
	}
	if err := s.liveAppByBundle(ctx, app); err != nil {
		return nil, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id := gameID("ach", a.ID, app, key)
	var cur CoreAchievement
	if ok, err := s.get(ctx, fAccounts, "CoreAchievement", id, &cur); err != nil {
		return nil, false, err
	} else if ok {
		return &cur, false, nil
	}
	have, err := s.Achievements(ctx, a, app)
	if err != nil {
		return nil, false, err
	}
	if len(have) >= MaxAchievementsPerApp {
		return nil, false, aerr(409, "too_many", "this app has reached the achievement limit")
	}
	x := CoreAchievement{ID: id, Account: a.ID, App: app, Key: key, UnlockedMs: s.nowMs()}
	if err := s.put(ctx, fAccounts, "CoreAchievement", id, &x, nil); err != nil {
		return nil, false, err
	}
	return &x, true, nil
}

// SubmitScore keeps the account's best score on a board. Returns the kept score.
func (s *Service) SubmitScore(ctx context.Context, a *Account, app, board string, score int64) (int64, error) {
	if err := checkGameKey("board", board); err != nil {
		return 0, err
	}
	if a.AgeBand == BandUnder13 {
		return 0, aerr(403, "age_limited", "leaderboards are not available for accounts under 13")
	}
	if err := s.requireNotRestricted(a); err != nil {
		return 0, err
	}
	if score < 0 || score > 1<<53 {
		return 0, aerr(400, "bad_score", "score must be between 0 and 2^53")
	}
	if err := s.liveAppByBundle(ctx, app); err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id := gameID("score", a.ID, app, board)
	var cur CoreScore
	ok, err := s.get(ctx, fAccounts, "CoreScore", id, &cur)
	if err != nil {
		return 0, err
	}
	if ok && cur.Score >= score {
		return cur.Score, nil
	}
	x := CoreScore{ID: id, Account: a.ID, App: app, Board: board, Score: score, Ms: s.nowMs()}
	return score, s.put(ctx, fAccounts, "CoreScore", id, &x, nil)
}

// Leaderboard returns the top rows (players with a visible profile only), best first; ties go to the
// earlier score.
func (s *Service) Leaderboard(ctx context.Context, viewer *Account, app, board string, limit int) ([]LeaderRow, error) {
	if err := checkGameKey("board", board); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	var scores []CoreScore
	err := s.listGame(ctx, "CoreScore", func(_ int64, v interface{}) bool {
		x := v.(*CoreScore)
		if x.App == app && x.Board == board {
			scores = append(scores, *x)
		}
		return true
	}, func() interface{} { return &CoreScore{} })
	if err != nil {
		return nil, err
	}
	sort.Slice(scores, func(i, j int) bool {
		if scores[i].Score != scores[j].Score {
			return scores[i].Score > scores[j].Score
		}
		return scores[i].Ms < scores[j].Ms
	})
	out := []LeaderRow{}
	for _, sc := range scores {
		if len(out) >= limit {
			break
		}
		var p CoreProfile
		ok, err := s.get(ctx, fAccounts, "CoreProfile", sc.Account, &p)
		if err != nil {
			return nil, err
		}
		if !ok || p.Hidden {
			continue
		}
		out = append(out, LeaderRow{Rank: len(out) + 1, Handle: p.Handle, Avatar: p.Avatar, Score: sc.Score, Mine: viewer != nil && viewer.ID == sc.Account})
	}
	return out, nil
}

// LoadSave returns a cloud save slot, or nil.
func (s *Service) LoadSave(ctx context.Context, a *Account, app, slot string) (*CoreSave, error) {
	if err := checkGameKey("slot", slot); err != nil {
		return nil, err
	}
	var x CoreSave
	ok, err := s.get(ctx, fAccounts, "CoreSave", gameID("save", a.ID, app, slot), &x)
	if err != nil || !ok {
		return nil, err
	}
	return &x, nil
}

// StoreSave writes a slot. ifVersion < 0 skips the check; otherwise it must equal the stored version
// (0 = the slot must not exist yet).
func (s *Service) StoreSave(ctx context.Context, a *Account, app, slot string, data []byte, ifVersion int64) (*CoreSave, error) {
	if err := checkGameKey("slot", slot); err != nil {
		return nil, err
	}
	if len(data) > MaxSaveBytes {
		return nil, aerr(413, "too_large", "a cloud save is at most 64 KiB")
	}
	if err := s.liveAppByBundle(ctx, app); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id := gameID("save", a.ID, app, slot)
	var cur CoreSave
	ok, err := s.get(ctx, fAccounts, "CoreSave", id, &cur)
	if err != nil {
		return nil, err
	}
	if ifVersion >= 0 && ifVersion != cur.Version {
		return nil, aerr(409, "save_conflict", "the save changed since it was loaded")
	}
	if !ok {
		n := 0
		_ = s.listGame(ctx, "CoreSave", func(_ int64, v interface{}) bool {
			x := v.(*CoreSave)
			if x.Account == a.ID && x.App == app {
				n++
			}
			return true
		}, func() interface{} { return &CoreSave{} })
		if n >= MaxSaveSlots {
			return nil, aerr(409, "too_many", "this app already uses all 8 save slots")
		}
	}
	x := CoreSave{ID: id, Account: a.ID, App: app, Slot: slot, Data: base64.StdEncoding.EncodeToString(data), Version: cur.Version + 1, Ms: s.nowMs()}
	if err := s.put(ctx, fAccounts, "CoreSave", id, &x, nil); err != nil {
		return nil, err
	}
	return &x, nil
}

// deleteCoreGameLocked removes an account's achievements, scores and saves. Callers hold s.mu.
func (s *Service) deleteCoreGameLocked(ctx context.Context, account int64) error {
	for _, box := range []string{"CoreAchievement", "CoreScore", "CoreSave"} {
		recs, err := s.st.List(ctx, fAccounts, box)
		if err != nil {
			return err
		}
		for _, r := range recs {
			var x struct {
				Account int64 `rx:"Account"`
			}
			if err := DecodeRecord(r.ID, r.Body, &x); err != nil {
				return err
			}
			if x.Account == account {
				if err := s.st.Delete(ctx, fAccounts, box, r.ID); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (s *Service) coreGameRoutes(ses func(string, bool, apiHandler)) {
	base := "/v1/coreplayers/apps/{app}"
	ses("GET "+base+"/achievements", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		v, err := s.Achievements(r.Context(), a, r.PathValue("app"))
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"achievements": v})
		return nil
	})
	ses("POST "+base+"/achievements", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		var in struct {
			Key string `json:"key"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		x, isNew, err := s.UnlockAchievement(r.Context(), a, r.PathValue("app"), in.Key)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"achievement": x, "new": isNew})
		return nil
	})
	ses("POST "+base+"/leaderboards/{board}", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		var in struct {
			Score int64 `json:"score"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		best, err := s.SubmitScore(r.Context(), a, r.PathValue("app"), r.PathValue("board"), in.Score)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"best": best})
		return nil
	})
	ses("GET "+base+"/leaderboards/{board}", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		rows, err := s.Leaderboard(r.Context(), a, r.PathValue("app"), r.PathValue("board"), n)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"rows": rows})
		return nil
	})
	ses("GET "+base+"/saves/{slot}", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		x, err := s.LoadSave(r.Context(), a, r.PathValue("app"), r.PathValue("slot"))
		if err != nil {
			return err
		}
		if x == nil {
			writeJSON(w, 200, map[string]interface{}{"exists": false, "version": 0})
			return nil
		}
		writeJSON(w, 200, map[string]interface{}{"exists": true, "version": x.Version, "data": x.Data, "ms": x.Ms})
		return nil
	})
	ses("PUT "+base+"/saves/{slot}", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		var in struct {
			Data      string `json:"data"` // base64
			IfVersion *int64 `json:"ifVersion"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		raw, err := base64.StdEncoding.DecodeString(in.Data)
		if err != nil {
			return aerr(400, "bad_data", "data must be base64")
		}
		iv := int64(-1)
		if in.IfVersion != nil {
			iv = *in.IfVersion
		}
		x, err := s.StoreSave(r.Context(), a, r.PathValue("app"), r.PathValue("slot"), raw, iv)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"version": x.Version})
		return nil
	})
}
