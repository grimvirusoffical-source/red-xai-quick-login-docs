package racore

import (
	"context"
	"net/http"
	"regexp"
	"strings"
)

// Core Players, the basics (SPEC §9.7): ONE thing is built, a player profile with a handle and a preset
// avatar that is separate from the account email. NOT built: friends, achievements, leaderboards, cloud
// saves, presence, avatar uploads, and handle moderation beyond the reserved-word list below.
//
// Rules: no profile for the under-13 age group; handles are 3-20 characters (letters, digits, _ and -),
// unique ignoring case, never an email-like or reserved name; a profile can be hidden (then nobody can look
// it up) and deleted; terminating an account deletes its profile and frees the handle.

// CoreAvatars are the preset avatars. There is no upload.
var CoreAvatars = []string{"scythe-red", "scythe-violet", "apple-rot", "apple-green", "skull", "moth", "crow", "mushroom", "ember", "ghost", "worm", "bat"}

var handleRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{2,19}$`)

var reservedHandles = []string{"admin", "owner", "staff", "support", "moderator", "mod", "rottenapple", "rotten-apple", "redx", "gendragoon", "system", "root", "grimvirus", "infected-nation", "official"}

type CoreProfile struct {
	ID        int64  `rx:",id"` // the account id
	Handle    string `rx:"Handle"`
	Avatar    string `rx:"Avatar"`
	Hidden    bool   `rx:"Hidden"`
	CreatedMs int64  `rx:"CreatedMs"`
}

type coreHandle struct {
	ID      int64  `rx:",id"`
	Key     string `rx:"Key"`
	Account int64  `rx:"Account"`
}

// CoreProfileView is what other people may see.
type CoreProfileView struct {
	Handle string `json:"handle"`
	Avatar string `json:"avatar"`
}

func validHandle(h string) error {
	if !handleRe.MatchString(h) {
		return aerr(400, "bad_handle", "a handle is 3 to 20 letters, digits, _ or -, starting with a letter or digit")
	}
	low := strings.ToLower(h)
	for _, r := range reservedHandles {
		if strings.Contains(strings.ReplaceAll(low, "_", "-"), r) {
			return aerr(400, "reserved_handle", "that handle is reserved")
		}
	}
	return nil
}

func validAvatar(a string) bool {
	for _, x := range CoreAvatars {
		if x == a {
			return true
		}
	}
	return false
}

func (s *Service) coreAllowed(a *Account) error {
	if a.AgeBand == BandUnder13 {
		return aerr(403, "age_limited", "Core Players profiles are not available for accounts under 13")
	}
	return nil
}

// MyCoreProfile returns the account's profile, or nil.
func (s *Service) MyCoreProfile(ctx context.Context, a *Account) (*CoreProfile, error) {
	var p CoreProfile
	ok, err := s.get(ctx, fAccounts, "CoreProfile", a.ID, &p)
	if err != nil || !ok {
		return nil, err
	}
	return &p, nil
}

// SaveCoreProfile creates or updates the profile. The handle is unique ignoring case.
func (s *Service) SaveCoreProfile(ctx context.Context, a *Account, handle, avatar string, hidden bool) (*CoreProfile, error) {
	if err := s.coreAllowed(a); err != nil {
		return nil, err
	}
	if err := s.requireNotRestricted(a); err != nil {
		return nil, err
	}
	if err := validHandle(handle); err != nil {
		return nil, err
	}
	if !validAvatar(avatar) {
		return nil, aerr(400, "bad_avatar", "choose one of the preset avatars")
	}
	key := strings.ToLower(handle)
	s.mu.Lock()
	defer s.mu.Unlock()
	var h coreHandle
	taken, err := s.getKeyed(ctx, fAccounts, "CoreHandle", key, &h, func() string { return h.Key })
	if err != nil {
		return nil, err
	}
	if taken && h.Account != a.ID {
		return nil, aerr(409, "handle_taken", "that handle is taken")
	}
	var cur CoreProfile
	had, err := s.get(ctx, fAccounts, "CoreProfile", a.ID, &cur)
	if err != nil {
		return nil, err
	}
	p := CoreProfile{ID: a.ID, Handle: handle, Avatar: avatar, Hidden: hidden, CreatedMs: s.nowMs()}
	if had {
		p.CreatedMs = cur.CreatedMs
		if strings.ToLower(cur.Handle) != key { // free the old handle
			if err := s.st.Delete(ctx, fAccounts, "CoreHandle", hid(strings.ToLower(cur.Handle))); err != nil {
				return nil, err
			}
		}
	}
	if err := s.put(ctx, fAccounts, "CoreHandle", hid(key), &coreHandle{ID: hid(key), Key: key, Account: a.ID}, nil); err != nil {
		return nil, err
	}
	if err := s.put(ctx, fAccounts, "CoreProfile", a.ID, &p, nil); err != nil {
		return nil, err
	}
	return &p, nil
}

// DeleteCoreProfile removes the profile and frees the handle.
func (s *Service) DeleteCoreProfile(ctx context.Context, account int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deleteCoreProfileLocked(ctx, account)
}

func (s *Service) deleteCoreProfileLocked(ctx context.Context, account int64) error {
	var cur CoreProfile
	ok, err := s.get(ctx, fAccounts, "CoreProfile", account, &cur)
	if err != nil || !ok {
		return err
	}
	if err := s.st.Delete(ctx, fAccounts, "CoreHandle", hid(strings.ToLower(cur.Handle))); err != nil {
		return err
	}
	return s.st.Delete(ctx, fAccounts, "CoreProfile", account)
}

// LookupCoreProfile finds a visible profile by handle (ignoring case). Hidden profiles are not found.
func (s *Service) LookupCoreProfile(ctx context.Context, handle string) (*CoreProfileView, error) {
	var h coreHandle
	key := strings.ToLower(strings.TrimSpace(handle))
	ok, err := s.getKeyed(ctx, fAccounts, "CoreHandle", key, &h, func() string { return h.Key })
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errNotFound
	}
	var p CoreProfile
	if ok, err := s.get(ctx, fAccounts, "CoreProfile", h.Account, &p); err != nil || !ok || p.Hidden {
		if err != nil {
			return nil, err
		}
		return nil, errNotFound
	}
	return &CoreProfileView{Handle: p.Handle, Avatar: p.Avatar}, nil
}

func (s *Service) coreRoutes(ses func(string, bool, apiHandler)) {
	type body struct {
		Handle string `json:"handle"`
		Avatar string `json:"avatar"`
		Hidden bool   `json:"hidden"`
	}
	ses("GET /v1/coreplayers/profile", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		p, err := s.MyCoreProfile(r.Context(), a)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"profile": p, "avatars": CoreAvatars, "available": a.AgeBand != BandUnder13})
		return nil
	})
	ses("PUT /v1/coreplayers/profile", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		var in body
		if err := decode(r, &in); err != nil {
			return err
		}
		p, err := s.SaveCoreProfile(r.Context(), a, in.Handle, in.Avatar, in.Hidden)
		if err != nil {
			return err
		}
		writeJSON(w, 200, p)
		return nil
	})
	ses("DELETE /v1/coreplayers/profile", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		if err := s.DeleteCoreProfile(r.Context(), a.ID); err != nil {
			return err
		}
		w.WriteHeader(204)
		return nil
	})
	ses("GET /v1/coreplayers/players/{handle}", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		ip := s.HashIP(s.clientIP(r))
		if s.events.count("core-lookup:"+itoa(a.ID), 60e9) >= 30 { // not a directory to scrape
			return aerr(429, "slow_down", "too many lookups")
		}
		s.events.add("core-lookup:" + itoa(a.ID))
		_ = ip
		v, err := s.LookupCoreProfile(r.Context(), r.PathValue("handle"))
		if err != nil {
			return aerr(404, "not_found", "no player with that handle")
		}
		writeJSON(w, 200, v)
		return nil
	})
}
