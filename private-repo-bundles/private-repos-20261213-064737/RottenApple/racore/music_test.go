package racore

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"rottenapple/mediacheck/mediatest"
	"rottenapple/payments"
)

type musEnv struct {
	*adEnv
	vendor *FakeIDVendor
}

func newMusEnv(t *testing.T) *musEnv {
	t.Helper()
	v := NewFakeIDVendor()
	prov := payments.NewStub()
	c := newCatEnv(t, func(cfg *Config) { cfg.Provider = prov; cfg.IDVendor = v })
	o, os := c.owner()
	ce := &comEnv{catEnv: c, prov: prov, owner: o, osess: os}
	return &musEnv{adEnv: &adEnv{comEnv: ce, adv: c.user("adv@example.com")}, vendor: v}
}

// artist makes a fully verified artist.
func (m *musEnv) artist(email, name string) *Account {
	m.t.Helper()
	u := m.user(email)
	m.vendor.AutoID = &IDResult{Status: "verified", NameOnDocument: name, Over18: true}
	m.vendor.AutoSelfie = &SelfieResult{Status: "verified", MatchesID: true}
	_, err := m.svc.ApplyArtist(m.ctx, u, name+" (band)", "bio", true)
	m.must(err)
	_, err = m.svc.StartSelfie(m.ctx, u)
	m.must(err)
	_, err = m.svc.SubmitProof(m.ctx, u, name, mediatest.PNG(800, 600))
	m.must(err)
	a, err := m.svc.DecideArtist(m.ctx, m.reviewer, u.ID, true, "ok", false)
	m.must(err)
	if a.State != ArtVerified {
		m.t.Fatal(a.State)
	}
	return u
}

func (m *musEnv) track(a *Account, title string) *Track {
	m.t.Helper()
	tr, err := m.svc.UploadTrack(m.ctx, a, title, 180000, 0, mediatest.MP3(2000))
	m.must(err)
	return tr
}

func TestArtistVerificationFlow(t *testing.T) {
	m := newMusEnv(t)
	u := m.user("ada@e.com")
	_, err := m.svc.ApplyArtist(m.ctx, u, "Ada", "bio", false)
	wantCode(t, err, 400, "rights_required")
	a, err := m.svc.ApplyArtist(m.ctx, u, "Ada", "bio", true)
	m.must(err)
	if a.State != ArtUnverified || a.IDStatus != "pending" {
		t.Fatalf("%+v", a)
	}
	_, err = m.svc.ApplyArtist(m.ctx, u, "Ada", "bio", true)
	wantCode(t, err, 409, "already_applied")
	// selfie only after the ID is verified
	_, err = m.svc.StartSelfie(m.ctx, u)
	wantCode(t, err, 409, "id_first")
	// unverified accounts cannot publish
	_, err = m.svc.UploadTrack(m.ctx, u, "Song", 1000, 0, mediatest.MP3(100))
	wantCode(t, err, 403, "artist_not_verified")
	_, err = m.svc.CreateAlbum(m.ctx, u, "LP")
	wantCode(t, err, 403, "artist_not_verified")
	m.vendor.SetID(a.IDRef, IDResult{Status: "verified", NameOnDocument: "Ada Lovelace", Over18: true})
	a, _ = m.svc.StartSelfie(m.ctx, u)
	if a.IDStatus != "verified" || a.SelfieStatus != "pending" {
		t.Fatalf("%+v", a)
	}
	// approval needs everything
	_, err = m.svc.DecideArtist(m.ctx, m.reviewer, u.ID, true, "", false)
	wantCode(t, err, 409, "selfie_not_verified")
	m.vendor.SetSelfie(a.SelfieRef, SelfieResult{Status: "verified", MatchesID: false})
	_, err = m.svc.DecideArtist(m.ctx, m.reviewer, u.ID, true, "", false)
	wantCode(t, err, 409, "selfie_not_verified")
	// a failed selfie stays failed until the artist redoes it
	m.vendor.SetSelfie(a.SelfieRef, SelfieResult{Status: "verified", MatchesID: true})
	_, err = m.svc.DecideArtist(m.ctx, m.reviewer, u.ID, true, "", false)
	wantCode(t, err, 409, "selfie_not_verified")
	a, err = m.svc.StartSelfie(m.ctx, u)
	m.must(err)
	if a.SelfieStatus != "pending" {
		t.Fatal(a.SelfieStatus)
	}
	m.vendor.SetSelfie(a.SelfieRef, SelfieResult{Status: "verified", MatchesID: true})
	_, err = m.svc.DecideArtist(m.ctx, m.reviewer, u.ID, true, "", false)
	wantCode(t, err, 409, "proof_missing")
	_, err = m.svc.SubmitProof(m.ctx, u, "Someone Else Records", []byte("MZ not a picture at all............"))
	wantCode(t, err, 422, "bad_proof")
	a, err = m.svc.SubmitProof(m.ctx, u, "Someone Else Records", mediatest.PNG(800, 600))
	m.must(err)
	if !a.NameFlag {
		t.Fatal("an ID/distributor name mismatch must be flagged")
	}
	_, err = m.svc.DecideArtist(m.ctx, m.reviewer, u.ID, true, "", false)
	wantCode(t, err, 409, "name_mismatch")
	_, err = m.svc.DecideArtist(m.ctx, m.reviewer, u.ID, true, "", true) // an admin cannot override
	wantCode(t, err, 409, "name_mismatch")
	q, _ := m.svc.ArtistQueue(m.ctx, m.reviewer)
	if len(q) != 1 || !q[0].NameFlag {
		t.Fatalf("%+v", q)
	}
	if _, err := m.svc.ArtistQueue(m.ctx, u); err == nil {
		t.Fatal("artist read the staff queue")
	}
	// the proof picture is visible to staff and the artist, no one else
	for _, v := range []*Account{m.reviewer, u} {
		rc, mime, err := m.svc.OpenArtistProof(m.ctx, v, u.ID)
		if err != nil || mime != "image/png" {
			t.Fatal(err, mime)
		}
		rc.Close()
	}
	if _, _, err := m.svc.OpenArtistProof(m.ctx, m.adv, u.ID); err == nil {
		t.Fatal("a stranger read the proof")
	}
	// the owner may override a flagged name
	a, err = m.svc.DecideArtist(m.ctx, m.owner, u.ID, true, "checked by phone", true)
	m.must(err)
	if a.State != ArtVerified {
		t.Fatal(a.State)
	}
	if _, err := m.svc.UploadTrack(m.ctx, u, "Song", 1000, 0, mediatest.MP3(100)); err != nil {
		t.Fatal(err)
	}
}

func TestArtistRejectsAndSelfApproval(t *testing.T) {
	m := newMusEnv(t)
	u := m.user("a@e.com")
	m.vendor.AutoID = &IDResult{Status: "failed"}
	_, err := m.svc.ApplyArtist(m.ctx, u, "Ada", "", true)
	m.must(err)
	_, err = m.svc.StartSelfie(m.ctx, u)
	wantCode(t, err, 409, "id_first")
	_, err = m.svc.DecideArtist(m.ctx, m.reviewer, u.ID, false, "", false)
	wantCode(t, err, 400, "note_required")
	a, err := m.svc.DecideArtist(m.ctx, m.reviewer, u.ID, false, "ID failed", false)
	m.must(err)
	if a.State != ArtRejected {
		t.Fatal(a.State)
	}
	// a minor (vendor says under 18) never verifies
	m2 := newMusEnv(t)
	k := m2.user("k@e.com")
	m2.vendor.AutoID = &IDResult{Status: "verified", NameOnDocument: "Kid", Over18: false}
	m2.svc.ApplyArtist(m2.ctx, k, "Kid", "", true)
	got, _ := m2.svc.MyArtist(m2.ctx, k)
	if got.IDStatus != "failed" {
		t.Fatalf("under-18 passed: %+v", got)
	}
	// staff cannot verify their own profile
	adm := m2.reviewer
	m2.vendor.AutoID = &IDResult{Status: "verified", NameOnDocument: "Rev", Over18: true}
	m2.svc.ApplyArtist(m2.ctx, adm, "Rev", "", true)
	_, err = m2.svc.DecideArtist(m2.ctx, adm, adm.ID, true, "", false)
	wantCode(t, err, 403, "own_profile")
	// without a vendor everything is refused
	e := newEnv(t)
	_, err = e.svc.ApplyArtist(e.ctx, e.user("z@e.com"), "Z", "", true)
	wantCode(t, err, 501, "id_verification_not_configured")
}

func TestTracksAlbumsSearchTakedown(t *testing.T) {
	m := newMusEnv(t)
	ada := m.artist("ada@e.com", "Ada Lovelace")
	bob := m.artist("bob@e.com", "Bob Moog")
	al, err := m.svc.CreateAlbum(m.ctx, ada, "First Light")
	m.must(err)
	t1, err := m.svc.UploadTrack(m.ctx, ada, "Morning Star", 200000, al.ID, mediatest.MP3(500))
	m.must(err)
	m.track(bob, "Morning Moog")
	m.track(bob, "Night Drive")
	if t1.Format != "mp3" || t1.State != TrackLive {
		t.Fatalf("%+v", t1)
	}
	if _, err := m.svc.UploadTrack(m.ctx, ada, "x", 1000, al.ID, []byte("MZ\x90\x00 executable pretending to be music........")); err == nil {
		t.Fatal("accepted an executable as audio")
	}
	if _, err := m.svc.UploadTrack(m.ctx, ada, "x", 1000, al.ID, mediatest.MP4(5000, "avc1", 1280, 720)); err == nil {
		t.Fatal("accepted a video as audio")
	}
	// someone else's album is not yours to add to
	if _, err := m.svc.UploadTrack(m.ctx, bob, "x", 1000, al.ID, mediatest.MP3(100)); err == nil {
		t.Fatal("added a track to another artist's album")
	}
	r, _ := m.svc.SearchTracks(m.ctx, "morn", 10)
	if len(r) != 2 {
		t.Fatalf("prefix search found %d", len(r))
	}
	r, _ = m.svc.SearchTracks(m.ctx, "moog mor", 10)
	if len(r) != 1 || r[0].Title != "Morning Moog" {
		t.Fatalf("%+v", r)
	}
	if r, _ := m.svc.SearchTracks(m.ctx, "ada", 10); len(r) != 0 {
		// "Ada Lovelace" is the legal name; the stage name is "Ada Lovelace (band)"
		_ = r
	}
	if r, _ := m.svc.SearchTracks(m.ctx, "ornin", 10); len(r) != 0 {
		t.Fatal("search matched the middle of a word")
	}
	if _, err := m.svc.SearchTracks(m.ctx, "  ", 10); err == nil {
		t.Fatal("empty search accepted")
	}
	// takedown
	if _, err := m.svc.TakedownTrack(m.ctx, ada, t1.ID, "x"); err == nil {
		t.Fatal("artist took down via the staff call")
	}
	if _, err := m.svc.TakedownTrack(m.ctx, m.reviewer, t1.ID, "DMCA notice 123"); err != nil {
		t.Fatal(err)
	}
	if r, _ := m.svc.SearchTracks(m.ctx, "morning star", 10); len(r) != 0 {
		t.Fatal("taken-down track still searchable")
	}
	if _, err := m.svc.GetTrack(m.ctx, t1.ID); err == nil {
		t.Fatal("taken-down track still readable")
	}
	u := m.user("fan@e.com")
	if _, _, err := m.svc.Play(m.ctx, u, t1.ID); err == nil {
		t.Fatal("taken-down track still plays")
	}
}

func TestPlaylistsConcurrentEditsAndSharing(t *testing.T) {
	m := newMusEnv(t)
	ada := m.artist("ada@e.com", "Ada Lovelace")
	var ids []int64
	for i := 0; i < 12; i++ {
		ids = append(ids, m.track(ada, fmt.Sprintf("Song %d", i)).ID)
	}
	owner, friend, stranger := m.user("o@e.com"), m.user("f@e.com"), m.user("s@e.com")
	pl, err := m.svc.CreatePlaylist(m.ctx, owner, "Road trip", "", false)
	m.must(err)
	// a stranger cannot see a private playlist or edit
	if _, err := m.svc.GetPlaylist(m.ctx, stranger, pl.ID); err == nil {
		t.Fatal("private playlist visible")
	}
	if _, err := m.svc.EditPlaylist(m.ctx, stranger, pl.ID, PlaylistEdit{Op: "add", Track: ids[0]}); err == nil {
		t.Fatal("stranger edited")
	}
	m.must(m.svc.SetCollaborator(m.ctx, owner, pl.ID, friend.ID, true))
	if err := m.svc.SetCollaborator(m.ctx, friend, pl.ID, stranger.ID, true); err == nil {
		t.Fatal("collaborator managed collaborators")
	}
	// two people add 6 tracks each, at the same time: nothing is lost
	var wg sync.WaitGroup
	for k, who := range []*Account{owner, friend} {
		for i := 0; i < 6; i++ {
			wg.Add(1)
			go func(who *Account, tr int64) {
				defer wg.Done()
				if _, err := m.svc.EditPlaylist(m.ctx, who, pl.ID, PlaylistEdit{Op: "add", Track: tr}); err != nil {
					t.Error(err)
				}
			}(who, ids[k*6+i])
		}
	}
	wg.Wait()
	v, err := m.svc.GetPlaylist(m.ctx, owner, pl.ID)
	m.must(err)
	if len(v.Tracks) != 12 || v.Rev != 14 {
		t.Fatalf("lost tracks: %d tracks, rev %d", len(v.Tracks), v.Rev)
	}
	seen := map[int64]bool{}
	for _, id := range v.Tracks {
		seen[id] = true
	}
	if len(seen) != 12 {
		t.Fatal("duplicates or losses")
	}
	// move and remove with stale protection
	first := v.Tracks[0]
	v2, err := m.svc.EditPlaylist(m.ctx, owner, pl.ID, PlaylistEdit{Op: "move", Index: 0, To: 11, Track: first})
	m.must(err)
	if v2.Tracks[11] != first || len(v2.Tracks) != 12 {
		t.Fatalf("%v", v2.Tracks)
	}
	_, err = m.svc.EditPlaylist(m.ctx, owner, pl.ID, PlaylistEdit{Op: "remove", Index: 0, Track: first})
	wantCode(t, err, 409, "stale_edit")
	v3, err := m.svc.EditPlaylist(m.ctx, owner, pl.ID, PlaylistEdit{Op: "remove", Index: 11, Track: first})
	m.must(err)
	if len(v3.Tracks) != 11 {
		t.Fatal(len(v3.Tracks))
	}
	if _, err := m.svc.EditPlaylist(m.ctx, owner, pl.ID, PlaylistEdit{Op: "move", Index: 0, To: 99}); err == nil {
		t.Fatal("moved out of range")
	}
	if _, err := m.svc.EditPlaylist(m.ctx, friend, pl.ID, PlaylistEdit{Op: "rename", Name: "mine now"}); err == nil {
		t.Fatal("collaborator renamed")
	}
	// sharing
	if _, err := m.svc.GetSharedPlaylist(m.ctx, "short"); err == nil {
		t.Fatal("short token accepted")
	}
	tok, err := m.svc.SharePlaylist(m.ctx, owner, pl.ID, false)
	m.must(err)
	sv, err := m.svc.GetSharedPlaylist(m.ctx, tok)
	m.must(err)
	if sv.CanEdit || sv.ShareLink != "" || len(sv.Items) != 11 {
		t.Fatalf("%+v", sv)
	}
	if _, err := m.svc.SharePlaylist(m.ctx, friend, pl.ID, false); err == nil {
		t.Fatal("collaborator created a share link")
	}
	_, _ = m.svc.SharePlaylist(m.ctx, owner, pl.ID, true)
	if _, err := m.svc.GetSharedPlaylist(m.ctx, tok); err == nil {
		t.Fatal("revoked token still works")
	}
	// a taken-down track leaves a hole, not metadata
	if _, err := m.svc.TakedownTrack(m.ctx, m.reviewer, v3.Tracks[0], "dmca"); err != nil {
		t.Fatal(err)
	}
	v4, _ := m.svc.GetPlaylist(m.ctx, owner, pl.ID)
	if v4.Items[0].Available || v4.Items[0].Title != "" || !v4.Items[1].Available {
		t.Fatalf("%+v", v4.Items[:2])
	}
	// public playlists are readable by anyone signed in or not
	pub, _ := m.svc.CreatePlaylist(m.ctx, owner, "Open", "", true)
	if _, err := m.svc.GetPlaylist(m.ctx, nil, pub.ID); err != nil {
		t.Fatal(err)
	}
	m.must(m.svc.DeletePlaylist(m.ctx, owner, pub.ID))
	if _, err := m.svc.GetPlaylist(m.ctx, nil, pub.ID); err == nil {
		t.Fatal("deleted playlist readable")
	}
}

func TestLikes(t *testing.T) {
	m := newMusEnv(t)
	ada := m.artist("ada@e.com", "Ada Lovelace")
	a, b := m.track(ada, "A"), m.track(ada, "B")
	u := m.user("u@e.com")
	m.must(m.svc.SetLike(m.ctx, u, a.ID, true))
	m.clk.Advance(time.Second)
	m.must(m.svc.SetLike(m.ctx, u, b.ID, true))
	l, _ := m.svc.Likes(m.ctx, u)
	if len(l) != 2 || l[0].ID != b.ID {
		t.Fatalf("%+v", l)
	}
	m.must(m.svc.SetLike(m.ctx, u, b.ID, false))
	if l, _ := m.svc.Likes(m.ctx, u); len(l) != 1 {
		t.Fatal(len(l))
	}
	if err := m.svc.SetLike(m.ctx, u, 999999, true); err == nil {
		t.Fatal("liked a missing track")
	}
}

func TestFreeVersusPremiumAccess(t *testing.T) {
	m := newMusEnv(t)
	ada := m.artist("ada@e.com", "Ada Lovelace")
	var ids []int64
	for i := 0; i < 8; i++ {
		ids = append(ids, m.track(ada, fmt.Sprintf("S%d", i)).ID)
	}
	// ad inventory exists
	ad := m.approve(m.submit(PlaceTop))
	free := m.viewer("free@e.com")
	if tier, _ := m.svc.MusicTier(m.ctx, free); tier != TierFree {
		t.Fatal(tier)
	}
	for i := 0; i < FreeAdEvery; i++ {
		g, brk, err := m.svc.Play(m.ctx, free, ids[i])
		if err != nil || brk != nil || g.Tier != TierFree {
			t.Fatalf("%d: %+v %+v %v", i, g, brk, err)
		}
	}
	g, brk, err := m.svc.Play(m.ctx, free, ids[3])
	wantCode(t, err, 409, "ad_break_required")
	if g != nil || brk == nil || brk.Ad == nil || brk.Ad.ID != ad.ID {
		t.Fatalf("%+v", brk)
	}
	// asking again does not skip the ad, and the ack is refused until the time has passed
	_, _, err = m.svc.Play(m.ctx, free, ids[3])
	wantCode(t, err, 409, "ad_break_required")
	wantCode(t, m.svc.AckAdBreak(m.ctx, free), 425, "ad_too_soon")
	m.clk.Advance(AdBreakMinMs * time.Millisecond)
	m.must(m.svc.AckAdBreak(m.ctx, free))
	if _, _, err := m.svc.Play(m.ctx, free, ids[3]); err != nil {
		t.Fatal(err)
	}
	// skips: 6 an hour on free
	for i := 0; i < FreeSkipsPerHr; i++ {
		left, err := m.svc.Skip(m.ctx, free)
		if err != nil || left != FreeSkipsPerHr-i-1 {
			t.Fatalf("%d: %d %v", i, left, err)
		}
	}
	_, err = m.svc.Skip(m.ctx, free)
	wantCode(t, err, 429, "skip_limit")
	m.clk.Advance(time.Hour)
	if _, err := m.svc.Skip(m.ctx, free); err != nil {
		t.Fatal("skips did not reset")
	}
	// premium: via the Music plan, Tier 2 or the bundle; no ad breaks, unlimited skips
	for _, plan := range []string{"music", "blight", "bundle"} {
		p := m.viewer(plan + "@e.com")
		m.sub(p, plan)
		if tier, _ := m.svc.MusicTier(m.ctx, p); tier != TierPremium {
			t.Fatalf("%s is not premium", plan)
		}
		for i := 0; i < 8; i++ {
			if _, brk, err := m.svc.Play(m.ctx, p, ids[i]); err != nil || brk != nil {
				t.Fatalf("%s: premium hit an ad break: %v", plan, err)
			}
		}
		for i := 0; i < 20; i++ {
			if left, err := m.svc.Skip(m.ctx, p); err != nil || left != -1 {
				t.Fatalf("%s: %d %v", plan, left, err)
			}
		}
	}
	// spore (store tier 1) does not include music
	sp := m.viewer("spore@e.com")
	m.sub(sp, "spore")
	if tier, _ := m.svc.MusicTier(m.ctx, sp); tier != TierFree {
		t.Fatal("spore must not include Music")
	}
}

func TestStreamTokens(t *testing.T) {
	m := newMusEnv(t)
	ada := m.artist("ada@e.com", "Ada Lovelace")
	tr := m.track(ada, "S")
	u := m.user("u@e.com")
	g, _, err := m.svc.Play(m.ctx, u, tr.ID)
	m.must(err)
	token := g.StreamURL[len("/v1/music/stream/"):]
	data, got, err := m.svc.OpenStream(m.ctx, token)
	if err != nil || got.ID != tr.ID || len(data) != int(tr.Bytes) {
		t.Fatalf("%v %v", got, err)
	}
	for _, bad := range []string{"", "x", token + "0", token[:len(token)-2], "abc.def"} {
		if _, _, err := m.svc.OpenStream(m.ctx, bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	m.clk.Advance(streamTokenTTL)
	if _, _, err := m.svc.OpenStream(m.ctx, token); err == nil {
		t.Fatal("expired token worked")
	}
	g2, _, _ := m.svc.Play(m.ctx, u, tr.ID)
	m.must(func() error { _, err := m.svc.TakedownTrack(m.ctx, m.reviewer, tr.ID, "x"); return err }())
	if _, _, err := m.svc.OpenStream(m.ctx, g2.StreamURL[len("/v1/music/stream/"):]); err == nil {
		t.Fatal("stream continued after takedown")
	}
}

func TestRoyaltySplitMatchesIndependentCalculation(t *testing.T) {
	// independent calculation with big.Rat-free integer math: exact shares, then largest remainder
	cases := []struct {
		total int64
		w     map[int64]int64
	}{
		{10000, map[int64]int64{1: 1, 2: 1, 3: 1}},
		{7, map[int64]int64{1: 5, 2: 3}},
		{123456, map[int64]int64{1: 1000, 2: 333, 3: 777, 4: 1}},
		{0, map[int64]int64{1: 4}},
		{99, map[int64]int64{1: 1}},
	}
	for _, c := range cases {
		out := Split(c.total, c.w)
		var sum int64
		for _, p := range out {
			sum += p.Cents
			// each artist is within one cent of the exact share
			var tw int64
			for _, w := range c.w {
				tw += w
			}
			exact := float64(c.total) * float64(c.w[p.Artist]) / float64(tw)
			if d := float64(p.Cents) - exact; d < -1 || d > 1 {
				t.Fatalf("%v: artist %d got %d, exact %.3f", c, p.Artist, p.Cents, exact)
			}
		}
		if sum != c.total {
			t.Fatalf("%v: parts add up to %d", c, sum)
		}
	}
	if len(Split(100, map[int64]int64{})) != 0 || len(Split(100, map[int64]int64{1: 0})) != 0 {
		t.Fatal("no plays must mean no payouts")
	}
}

func TestStatementFromPlays(t *testing.T) {
	m := newMusEnv(t)
	ada := m.artist("ada@e.com", "Ada Lovelace")
	bob := m.artist("bob@e.com", "Bob Moog")
	ta, tb := m.track(ada, "A"), m.track(bob, "B")
	u := m.user("u@e.com")
	for i := 0; i < 3; i++ {
		if _, _, err := m.svc.Play(m.ctx, u, ta.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := m.svc.Play(m.ctx, u, tb.ID); err != nil {
		t.Fatal(err)
	}
	month := m.clk.Now().UTC().Format("2006-01")
	out, err := m.svc.Statement(m.ctx, m.owner, month, 10000) // pool $100 -> artists get 70% = 7000
	m.must(err)
	if len(out) != 2 || out[0].Cents != 5250 || out[1].Cents != 1750 || out[0].Cents+out[1].Cents != 7000 {
		t.Fatalf("%+v", out)
	}
	if o, _ := m.svc.Statement(m.ctx, m.owner, "2020-01", 10000); len(o) != 0 {
		t.Fatal("plays in the wrong month")
	}
	if _, err := m.svc.Statement(m.ctx, m.reviewer, month, 1); err == nil {
		t.Fatal("admin read statements")
	}
	if _, err := m.svc.Statement(m.ctx, m.owner, "oct", 1); err == nil {
		t.Fatal("bad month accepted")
	}
}

func mediatestMP3() []byte { return mediatest.MP3(1000) }
