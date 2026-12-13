package racore

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"rottenapple/mediacheck"
)

// Rotten Apple Music backend (SPEC §16).
//
// WHAT THIS IS: artist verification (ID, selfie, distributor proof, through a stub vendor seam),
// tracks and albums stored in a RedX pack, playlists (collaborative, shareable), likes, search,
// the free-versus-premium access split (ads between songs and a skip limit on free), play counts and
// a royalty statement calculator, and listen-live rooms (musichub.go).
//
// WHAT THIS IS NOT: there is NO music catalog and NO licensing. Nothing here is licensed to play
// anyone's recordings except what a verified artist uploads and warrants they own. There is no
// transcoding or loudness normalization (files are served as uploaded), no offline downloads, no
// DRM, no recommendations, and the money side of royalties is a calculator, not payouts.

const packMusicProof = "music-proof"

// Music limits and policy numbers (proposals where SPEC says so).
const (
	MaxTrackBytes   = 64 << 20
	MaxProofBytes   = 5 << 20
	MaxTrackMs      = 60 * 60 * 1000
	FreeSkipsPerHr  = 6 // PROPOSAL: SPEC §16.2 "limited skips"
	FreeAdEvery     = 3 // PROPOSAL: an ad break after every 3 tracks on the free plan
	AdBreakMinMs    = 15_000
	MaxPlaylistSize = 1000
	MaxRoomMembers  = 50 // SPEC §16.5
	ArtistSharePct  = 70 // PROPOSAL: SPEC §16.4
	streamTokenTTL  = 10 * time.Minute
)

// Artist verification states.
const (
	ArtUnverified = "unverified"
	ArtVerified   = "verified"
	ArtRejected   = "rejected"
)

// Artist is a profile plus its verification evidence state. Staff see the vendor's answers and the
// distributor proof picture, never an ID document or a selfie.
type Artist struct {
	ID              int64  `rx:",id" json:"id"` // = account id
	Name            string `rx:"Name" json:"name"`
	Bio             string `rx:"Bio" json:"bio"`
	State           string `rx:"State" json:"state"`
	IDRef           string `rx:"IdRef" json:"-"`
	IDStatus        string `rx:"IdStatus" json:"idStatus"` // none | pending | verified | failed
	IDName          string `rx:"IdName" json:"idName"`
	SelfieRef       string `rx:"SelfieRef" json:"-"`
	SelfieStatus    string `rx:"SelfieStatus" json:"selfieStatus"` // none | pending | verified | failed
	DistributorName string `rx:"DistributorName" json:"distributorName"`
	ProofPack       string `rx:"ProofPack" json:"-"`
	ProofMime       string `rx:"ProofMime" json:"proofMime"`
	ProofState      string `rx:"ProofState" json:"proofState"` // none | submitted
	NameFlag        bool   `rx:"NameFlag" json:"nameFlag"`     // the ID name and the distributor account name differ
	Rights          bool   `rx:"Rights" json:"rights"`         // warranted they own what they upload
	DecidedBy       int64  `rx:"DecidedBy" json:"decidedBy"`
	DecidedMs       int64  `rx:"DecidedMs" json:"decidedMs"`
	Note            string `rx:"Note" json:"note"`
	CreatedMs       int64  `rx:"CreatedMs" json:"createdMs"`
}

func (s *Service) loadArtist(ctx context.Context, id int64) (*Artist, error) {
	var a Artist
	ok, err := s.get(ctx, fMusic, "Artist", id, &a)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errNotFound
	}
	return &a, nil
}

// ApplyArtist creates the profile and opens the vendor ID check. The artist warrants they own the
// rights to what they will upload.
func (s *Service) ApplyArtist(ctx context.Context, acct *Account, name, bio string, rights bool) (*Artist, error) {
	n, ok := cleanText(name, 60)
	if !ok || n == "" {
		return nil, aerr(400, "bad_name", "the artist name must be 1 to 60 characters")
	}
	b, ok := cleanText(bio, 1000)
	if !ok {
		return nil, aerr(400, "bad_bio", "the bio must be at most 1000 characters")
	}
	if !rights {
		return nil, aerr(400, "rights_required", "you must confirm that you own the rights to the music you upload")
	}
	s.mu.Lock()
	if _, err := s.loadArtist(ctx, acct.ID); err == nil {
		s.mu.Unlock()
		return nil, aerr(409, "already_applied", "you already have an artist profile")
	}
	s.mu.Unlock()
	ref, err := s.cfg.IDVendor.StartID(ctx, acct.ID, n)
	if err != nil {
		if errors.Is(err, ErrVendorNotConfigured) {
			return nil, aerr(501, "id_verification_not_configured", "identity verification is not set up on this server")
		}
		return nil, aerr(503, "id_vendor_unavailable", "identity verification is unavailable; try again later")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a := &Artist{ID: acct.ID, Name: n, Bio: b, State: ArtUnverified, IDRef: ref, IDStatus: "pending", SelfieStatus: "none", ProofState: "none", Rights: true, CreatedMs: s.nowMs()}
	return a, s.put(ctx, fMusic, "Artist", a.ID, a, nil)
}

// refreshArtist pulls vendor answers (ID, then selfie) and recomputes the name flag.
func (s *Service) refreshArtist(ctx context.Context, a *Artist) error {
	changed := false
	if a.IDStatus == "pending" {
		if r, err := s.cfg.IDVendor.IDResult(ctx, a.IDRef); err == nil {
			switch r.Status {
			case "verified":
				a.IDStatus, a.IDName = "verified", r.NameOnDocument
				if !r.Over18 {
					a.IDStatus = "failed"
				}
				changed = true
			case "failed":
				a.IDStatus, changed = "failed", true
			}
		}
	}
	if a.SelfieStatus == "pending" {
		if r, err := s.cfg.IDVendor.SelfieResult(ctx, a.SelfieRef); err == nil {
			switch r.Status {
			case "verified":
				if r.MatchesID {
					a.SelfieStatus = "verified"
				} else {
					a.SelfieStatus = "failed"
				}
				changed = true
			case "failed":
				a.SelfieStatus, changed = "failed", true
			}
		}
	}
	flag := a.IDStatus == "verified" && a.DistributorName != "" && normName(a.IDName) != normName(a.DistributorName)
	if flag != a.NameFlag {
		a.NameFlag, changed = flag, true
	}
	if changed {
		return s.put(ctx, fMusic, "Artist", a.ID, a, nil)
	}
	return nil
}

// MyArtist returns the caller's profile with fresh vendor answers.
func (s *Service) MyArtist(ctx context.Context, acct *Account) (*Artist, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadArtist(ctx, acct.ID)
	if err != nil {
		return nil, err
	}
	return a, s.refreshArtist(ctx, a)
}

// StartSelfie opens the selfie check. It only makes sense after the ID check passed.
func (s *Service) StartSelfie(ctx context.Context, acct *Account) (*Artist, error) {
	s.mu.Lock()
	a, err := s.loadArtist(ctx, acct.ID)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if err := s.refreshArtist(ctx, a); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if a.IDStatus != "verified" {
		s.mu.Unlock()
		return nil, aerr(409, "id_first", "the selfie check comes after your ID is verified")
	}
	if a.SelfieStatus == "pending" || a.SelfieStatus == "verified" {
		s.mu.Unlock()
		return a, nil
	}
	idRef := a.IDRef
	s.mu.Unlock()
	ref, err := s.cfg.IDVendor.StartSelfie(ctx, acct.ID, idRef)
	if err != nil {
		return nil, aerr(503, "id_vendor_unavailable", "identity verification is unavailable; try again later")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err = s.loadArtist(ctx, acct.ID)
	if err != nil {
		return nil, err
	}
	a.SelfieRef, a.SelfieStatus = ref, "pending"
	return a, s.put(ctx, fMusic, "Artist", a.ID, a, nil)
}

// SubmitProof stores a picture proving access to the distributor account (a screenshot of the
// distributor dashboard, for example) and the name shown on that account.
func (s *Service) SubmitProof(ctx context.Context, acct *Account, distributorName string, picture []byte) (*Artist, error) {
	dn, ok := cleanText(distributorName, 100)
	if !ok || dn == "" {
		return nil, aerr(400, "bad_distributor_name", "enter the account name shown at your distributor")
	}
	if len(picture) == 0 || len(picture) > MaxProofBytes {
		return nil, aerr(400, "bad_proof", "send a PNG or JPEG picture of up to 5 MB")
	}
	img, err := mediacheck.Image(picture, 30_000_000)
	if err != nil || img.Format == "webp" {
		return nil, aerr(422, "bad_proof", "the proof must be a PNG or JPEG picture")
	}
	sum := sha256hex(string(picture))
	name := fmt.Sprintf("proof-%d-%s", acct.ID, sum[:16])
	s.mu.Lock()
	if _, err := s.loadArtist(ctx, acct.ID); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	s.mu.Unlock()
	if err := s.st.PackPut(ctx, packMusicProof, name, bytes.NewReader(picture), int64(len(picture)), sum); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadArtist(ctx, acct.ID)
	if err != nil {
		return nil, err
	}
	if a.State == ArtVerified {
		return nil, aerr(409, "already_verified", "your profile is already verified")
	}
	a.DistributorName, a.ProofPack, a.ProofMime, a.ProofState = dn, name, img.Mime, "submitted"
	if err := s.refreshArtist(ctx, a); err != nil {
		return nil, err
	}
	return a, s.put(ctx, fMusic, "Artist", a.ID, a, nil)
}

// ArtistQueue lists profiles that staff should look at: everything not yet decided that has an
// ID result (or a proof) to look at, and everything with a mismatch flag.
func (s *Service) ArtistQueue(ctx context.Context, staff *Account) ([]Artist, error) {
	if !canReviewAds(staff) {
		return nil, errForbidden
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.st.List(ctx, fMusic, "Artist")
	if err != nil {
		return nil, err
	}
	out := []Artist{}
	for _, r := range recs {
		var a Artist
		if err := DecodeRecord(r.ID, r.Body, &a); err != nil {
			return nil, err
		}
		a.ID = r.ID
		if err := s.refreshArtist(ctx, &a); err != nil {
			return nil, err
		}
		if a.State == ArtUnverified {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedMs < out[j].CreatedMs })
	return out, nil
}

// OpenArtistProof lets staff see the proof picture (and the artist their own).
func (s *Service) OpenArtistProof(ctx context.Context, viewer *Account, artist int64) (io.ReadCloser, string, error) {
	if viewer.ID != artist && !canReviewAds(viewer) {
		return nil, "", errNotFound
	}
	s.mu.Lock()
	a, err := s.loadArtist(ctx, artist)
	s.mu.Unlock()
	if err != nil || a.ProofPack == "" {
		return nil, "", errNotFound
	}
	rc, err := s.st.PackGet(ctx, packMusicProof, a.ProofPack)
	return rc, a.ProofMime, err
}

// DecideArtist verifies or rejects an artist. Verifying needs a verified ID, a verified selfie that
// matches the ID, and a submitted proof; a name mismatch between the ID and the distributor account
// blocks it unless the owner overrides. Nobody verifies themselves.
func (s *Service) DecideArtist(ctx context.Context, staff *Account, artist int64, approve bool, note string, overrideMismatch bool) (*Artist, error) {
	if !canReviewAds(staff) {
		return nil, errForbidden
	}
	note = strings.TrimSpace(note)
	if len(note) > 500 || (!approve && note == "") {
		return nil, aerr(400, "note_required", "a rejection needs a note of at most 500 characters")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadArtist(ctx, artist)
	if err != nil {
		return nil, err
	}
	if a.ID == staff.ID {
		return nil, aerr(403, "own_profile", "you cannot verify yourself")
	}
	if err := s.refreshArtist(ctx, a); err != nil {
		return nil, err
	}
	if approve {
		switch {
		case a.IDStatus != "verified":
			return nil, aerr(409, "id_not_verified", "the ID check has not verified this person")
		case a.SelfieStatus != "verified":
			return nil, aerr(409, "selfie_not_verified", "the selfie check has not passed")
		case a.ProofState != "submitted":
			return nil, aerr(409, "proof_missing", "no distributor proof was submitted")
		case a.NameFlag && !(overrideMismatch && staff.HasRole(RoleOwner)):
			return nil, aerr(409, "name_mismatch", "the name on the ID does not match the distributor account (only the owner can override)")
		}
		a.State = ArtVerified
	} else {
		a.State = ArtRejected
	}
	a.DecidedBy, a.DecidedMs, a.Note = staff.ID, s.nowMs(), note
	if err := s.put(ctx, fMusic, "Artist", a.ID, a, nil); err != nil {
		return nil, err
	}
	return a, s.audit(ctx, staff.ID, "artist.decide", itoa(a.ID), 0, fmt.Sprintf("approve=%v %s", approve, note))
}

// ---- tracks and albums

// Track states.
const (
	TrackLive      = "live"
	TrackTakenDown = "taken_down"
)

// Track is one uploaded recording.
type Track struct {
	ID         int64  `rx:",id" json:"id"`
	Artist     int64  `rx:"Artist" json:"artist"`
	ArtistName string `rx:"ArtistName" json:"artistName"`
	Title      string `rx:"Title" json:"title"`
	Album      int64  `rx:"Album" json:"album"`
	Format     string `rx:"Format" json:"format"`
	Mime       string `rx:"Mime" json:"mime"`
	Bytes      int64  `rx:"Bytes" json:"bytes"`
	SHA        string `rx:"Sha" json:"sha256"`
	Pack       string `rx:"Pack" json:"-"`
	DurationMs int64  `rx:"DurationMs" json:"durationMs"` // declared by the artist; not read from the audio
	State      string `rx:"State" json:"state"`
	TakedownBy int64  `rx:"TakedownBy" json:"-"`
	Reason     string `rx:"Reason" json:"-"`
	CreatedMs  int64  `rx:"CreatedMs" json:"createdMs"`
	Explicit   bool   `rx:"Explicit" json:"explicit"` // declared by the artist; only a verified 18+ account sees or plays it
}

// Album groups tracks in order.
type Album struct {
	ID        int64   `rx:",id" json:"id"`
	Artist    int64   `rx:"Artist" json:"artist"`
	Title     string  `rx:"Title" json:"title"`
	Tracks    []int64 `rx:"Tracks" json:"tracks"`
	CreatedMs int64   `rx:"CreatedMs" json:"createdMs"`
}

func (s *Service) loadTrack(ctx context.Context, id int64) (*Track, error) {
	var t Track
	ok, err := s.get(ctx, fMusic, "Track", id, &t)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errNotFound
	}
	return &t, nil
}

// CreateAlbum makes an empty album for a verified artist.
func (s *Service) CreateAlbum(ctx context.Context, acct *Account, title string) (*Album, error) {
	t, ok := cleanText(title, 100)
	if !ok || t == "" {
		return nil, aerr(400, "bad_title", "the title must be 1 to 100 characters")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.verifiedArtistLocked(ctx, acct); err != nil {
		return nil, err
	}
	id, err := s.nextID(ctx, fMusic, "album")
	if err != nil {
		return nil, err
	}
	al := &Album{ID: id, Artist: acct.ID, Title: t, Tracks: []int64{}, CreatedMs: s.nowMs()}
	return al, s.put(ctx, fMusic, "Album", id, al, nil)
}

func (s *Service) verifiedArtistLocked(ctx context.Context, acct *Account) (*Artist, error) {
	a, err := s.loadArtist(ctx, acct.ID)
	if err != nil || a.State != ArtVerified {
		return nil, aerr(403, "artist_not_verified", "only verified artists can publish")
	}
	return a, nil
}

// UploadTrack stores a recording in the music pack. The file type is read from the bytes.
func (s *Service) UploadTrack(ctx context.Context, acct *Account, title string, durationMs int64, album int64, data []byte) (*Track, error) {
	return s.UploadTrackExplicit(ctx, acct, title, durationMs, album, data, false)
}

// UploadTrackExplicit is UploadTrack with the artist's explicit-content declaration.
func (s *Service) UploadTrackExplicit(ctx context.Context, acct *Account, title string, durationMs int64, album int64, data []byte, explicit bool) (*Track, error) {
	t, ok := cleanText(title, 100)
	if !ok || t == "" {
		return nil, aerr(400, "bad_title", "the title must be 1 to 100 characters")
	}
	if durationMs <= 0 || durationMs > MaxTrackMs {
		return nil, aerr(400, "bad_duration", "duration must be between 1 ms and 1 hour")
	}
	if len(data) == 0 || len(data) > MaxTrackBytes {
		return nil, aerr(400, "bad_audio", "send an audio file of up to 64 MB")
	}
	info, err := mediacheck.Audio(data)
	if err != nil {
		return nil, aerr(422, "bad_audio", "the file must be MP3, Ogg, FLAC, WAV or M4A audio")
	}
	s.mu.Lock()
	art, err := s.verifiedArtistLocked(ctx, acct)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if album != 0 {
		var al Album
		if ok, err := s.get(ctx, fMusic, "Album", album, &al); err != nil || !ok || al.Artist != acct.ID {
			s.mu.Unlock()
			return nil, errNotFound
		}
	}
	id, err := s.nextID(ctx, fMusic, "track")
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	sum := sha256hex(string(data))
	pack := fmt.Sprintf("track-%d", id)
	if err := s.st.PackPut(ctx, packMusic, pack, bytes.NewReader(data), int64(len(data)), sum); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tr := &Track{ID: id, Artist: acct.ID, ArtistName: art.Name, Title: t, Album: album, Format: info.Format, Mime: info.Mime, Bytes: int64(len(data)), SHA: sum, Pack: pack,
		DurationMs: durationMs, State: TrackLive, CreatedMs: s.nowMs(), Explicit: explicit}
	if err := s.put(ctx, fMusic, "Track", id, tr, nil); err != nil {
		return nil, err
	}
	if album != 0 {
		var al Album
		if _, err := s.get(ctx, fMusic, "Album", album, &al); err != nil {
			return nil, err
		}
		al.Tracks = append(al.Tracks, id)
		if err := s.put(ctx, fMusic, "Album", album, &al, nil); err != nil {
			return nil, err
		}
	}
	return tr, nil
}

// TakedownTrack removes a track from playback, search and playlists (it stays stored for the record).
func (s *Service) TakedownTrack(ctx context.Context, staff *Account, id int64, reason string) (*Track, error) {
	if !canReviewAds(staff) {
		return nil, errForbidden
	}
	if strings.TrimSpace(reason) == "" || len(reason) > 500 {
		return nil, aerr(400, "reason_required", "a reason is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.loadTrack(ctx, id)
	if err != nil {
		return nil, err
	}
	t.State, t.TakedownBy, t.Reason = TrackTakenDown, staff.ID, reason
	if err := s.put(ctx, fMusic, "Track", id, t, nil); err != nil {
		return nil, err
	}
	return t, s.audit(ctx, staff.ID, "track.takedown", fmt.Sprintf("track:%d", id), 0, reason)
}

// GetTrack returns a live track.
func (s *Service) GetTrack(ctx context.Context, id int64) (*Track, error) {
	return s.GetTrackFor(ctx, nil, id)
}

// canHearExplicit: only a verified 18+ account sees or plays explicit music (SPEC §17, D4).
func (s *Service) canHearExplicit(ctx context.Context, viewer *Account) bool {
	r, err := s.MaxRatingRank(ctx, viewer)
	return err == nil && r >= 2
}

// GetTrackFor is GetTrack for a viewer (nil = anonymous); explicit tracks are not found for anyone
// who is not a verified adult.
func (s *Service) GetTrackFor(ctx context.Context, viewer *Account, id int64) (*Track, error) {
	explicit := s.canHearExplicit(ctx, viewer)
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.loadTrack(ctx, id)
	if err != nil || t.State != TrackLive || (t.Explicit && !explicit) {
		return nil, errNotFound
	}
	return t, nil
}

// SearchTracks matches words against title and artist name (every word must match the start of a
// word: prefix search, no typo tolerance), live tracks only.
func (s *Service) SearchTracks(ctx context.Context, q string, limit int) ([]Track, error) {
	return s.SearchTracksFor(ctx, nil, q, limit)
}

// SearchTracksFor is SearchTracks for a viewer; explicit tracks are left out unless the viewer is a verified adult.
func (s *Service) SearchTracksFor(ctx context.Context, viewer *Account, q string, limit int) ([]Track, error) {
	explicit := s.canHearExplicit(ctx, viewer)
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	words := strings.Fields(strings.ToLower(q))
	if len(words) == 0 || len(words) > 6 || len(q) > 100 {
		return nil, aerr(400, "bad_query", "search for 1 to 6 words")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.st.List(ctx, fMusic, "Track")
	if err != nil {
		return nil, err
	}
	out := []Track{}
	for _, r := range recs {
		var t Track
		if err := DecodeRecord(r.ID, r.Body, &t); err != nil {
			return nil, err
		}
		t.ID = r.ID
		if t.State != TrackLive || (t.Explicit && !explicit) {
			continue
		}
		hay := strings.Fields(strings.ToLower(t.Title + " " + t.ArtistName))
		all := true
		for _, w := range words {
			found := false
			for _, h := range hay {
				if strings.HasPrefix(h, w) {
					found = true
					break
				}
			}
			if !found {
				all = false
				break
			}
		}
		if all {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Title != out[j].Title {
			return out[i].Title < out[j].Title
		}
		return out[i].ID < out[j].ID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// ---- playlists

// Playlist is an ordered list of tracks, shareable and optionally collaborative.
type Playlist struct {
	ID         int64   `rx:",id" json:"id"`
	Owner      int64   `rx:"Owner" json:"owner"`
	Name       string  `rx:"Name" json:"name"`
	Desc       string  `rx:"Desc" json:"description"`
	Public     bool    `rx:"Public" json:"public"`
	Collab     []int64 `rx:"Collab" json:"collaborators"`
	Tracks     []int64 `rx:"Tracks" json:"tracks"`
	ShareToken string  `rx:"ShareToken" json:"-"`
	Rev        int64   `rx:"Rev" json:"rev"`
	UpdatedMs  int64   `rx:"UpdatedMs" json:"updatedMs"`
}

// PlaylistView adds what the viewer may do and whether each track still plays.
type PlaylistView struct {
	Playlist
	Items     []PlaylistItem `json:"items"`
	CanEdit   bool           `json:"canEdit"`
	ShareLink string         `json:"shareToken,omitempty"` // only the owner sees the token
}

// PlaylistItem is one row of a playlist.
type PlaylistItem struct {
	Track     int64  `json:"track"`
	Title     string `json:"title"`
	Artist    string `json:"artist"`
	Available bool   `json:"available"`
}

func (p *Playlist) canEdit(acct int64) bool { return p.Owner == acct || containsID(p.Collab, acct) }

func containsID(l []int64, v int64) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

func (s *Service) loadPlaylist(ctx context.Context, id int64) (*Playlist, error) {
	var p Playlist
	ok, err := s.get(ctx, fMusic, "Playlist", id, &p)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errNotFound
	}
	return &p, nil
}

func (s *Service) savePlaylist(ctx context.Context, p *Playlist) error {
	p.Rev++
	p.UpdatedMs = s.nowMs()
	p.Tracks, p.Collab = nzIDs(p.Tracks), nzIDs(p.Collab)
	return s.put(ctx, fMusic, "Playlist", p.ID, p, nil)
}

func nzIDs(l []int64) []int64 {
	if l == nil {
		return []int64{}
	}
	return l
}

// CreatePlaylist makes a playlist owned by the account.
func (s *Service) CreatePlaylist(ctx context.Context, acct *Account, name, desc string, public bool) (*Playlist, error) {
	if public {
		if e := s.requireMayTransact(acct); e != nil { // no user-generated content visible to others for children
			return nil, e
		}
	}
	n, ok := cleanText(name, 80)
	if !ok || n == "" {
		return nil, aerr(400, "bad_name", "the name must be 1 to 80 characters")
	}
	d, ok := cleanText(desc, 300)
	if !ok {
		return nil, aerr(400, "bad_description", "the description must be at most 300 characters")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	mine, err := s.playlistsWhereLocked(ctx, func(p *Playlist) bool { return p.Owner == acct.ID })
	if err != nil {
		return nil, err
	}
	if len(mine) >= 200 {
		return nil, aerr(409, "too_many_playlists", "you have 200 playlists already")
	}
	id, err := s.nextID(ctx, fMusic, "playlist")
	if err != nil {
		return nil, err
	}
	p := &Playlist{ID: id, Owner: acct.ID, Name: n, Desc: d, Public: public}
	return p, s.savePlaylist(ctx, p)
}

func (s *Service) playlistsWhereLocked(ctx context.Context, keep func(*Playlist) bool) ([]Playlist, error) {
	recs, err := s.st.List(ctx, fMusic, "Playlist")
	if err != nil {
		return nil, err
	}
	out := []Playlist{}
	for _, r := range recs {
		var p Playlist
		if err := DecodeRecord(r.ID, r.Body, &p); err != nil {
			return nil, err
		}
		p.ID = r.ID
		if keep(&p) {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// MyPlaylists lists playlists the account owns or collaborates on.
func (s *Service) MyPlaylists(ctx context.Context, acct *Account) ([]Playlist, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.playlistsWhereLocked(ctx, func(p *Playlist) bool { return p.canEdit(acct.ID) })
}

func (s *Service) viewPlaylistLocked(ctx context.Context, p *Playlist, viewer int64, explicit bool) (*PlaylistView, error) {
	v := &PlaylistView{Playlist: *p, Items: []PlaylistItem{}, CanEdit: viewer != 0 && p.canEdit(viewer)}
	if viewer == p.Owner {
		v.ShareLink = p.ShareToken
	}
	for _, id := range p.Tracks {
		it := PlaylistItem{Track: id}
		if t, err := s.loadTrack(ctx, id); err == nil {
			it.Title, it.Artist, it.Available = t.Title, t.ArtistName, t.State == TrackLive && (explicit || !t.Explicit)
		}
		if !it.Available {
			it.Title, it.Artist = "", "" // a taken-down track leaves no metadata behind
		}
		v.Items = append(v.Items, it)
	}
	return v, nil
}

// GetPlaylist returns a playlist the viewer may see: their own, one they collaborate on, or a public one.
func (s *Service) GetPlaylist(ctx context.Context, viewer *Account, id int64) (*PlaylistView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.loadPlaylist(ctx, id)
	if err != nil {
		return nil, err
	}
	if !p.Public && (viewer == nil || !p.canEdit(viewer.ID)) {
		return nil, errNotFound
	}
	var vid int64
	if viewer != nil {
		vid = viewer.ID
	}
	return s.viewPlaylistLocked(ctx, p, vid, s.canHearExplicit(ctx, viewer))
}

// GetSharedPlaylist opens a playlist through its share token (read-only).
func (s *Service) GetSharedPlaylist(ctx context.Context, token string) (*PlaylistView, error) {
	if len(token) < 20 {
		return nil, errNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	l, err := s.playlistsWhereLocked(ctx, func(p *Playlist) bool {
		return p.ShareToken != "" && hmac.Equal([]byte(p.ShareToken), []byte(token))
	})
	if err != nil || len(l) != 1 {
		return nil, errNotFound
	}
	v, err := s.viewPlaylistLocked(ctx, &l[0], 0, false)
	if v != nil {
		v.CanEdit = false
	}
	return v, err
}

// ShareToken creates (or, with revoke, removes) the playlist's share token. Owner only.
func (s *Service) SharePlaylist(ctx context.Context, acct *Account, id int64, revoke bool) (string, error) {
	if e := s.requireMayTransact(acct); e != nil && !revoke {
		return "", e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.loadPlaylist(ctx, id)
	if err != nil || p.Owner != acct.ID {
		return "", errNotFound
	}
	if revoke {
		p.ShareToken = ""
	} else {
		var b [18]byte
		if _, err := rand.Read(b[:]); err != nil {
			return "", err
		}
		p.ShareToken = base64.RawURLEncoding.EncodeToString(b[:])
	}
	return p.ShareToken, s.savePlaylist(ctx, p)
}

// EditPlaylist applies one change under the service lock, so two people editing at once cannot lose
// each other's tracks. op: add (track), remove (index), move (index, to), rename (name).
type PlaylistEdit struct {
	Op    string `json:"op"`
	Track int64  `json:"track"`
	Index int    `json:"index"`
	To    int    `json:"to"`
	Name  string `json:"name"`
}

func (s *Service) EditPlaylist(ctx context.Context, acct *Account, id int64, e PlaylistEdit) (*PlaylistView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.loadPlaylist(ctx, id)
	if err != nil || !p.canEdit(acct.ID) {
		return nil, errNotFound
	}
	switch e.Op {
	case "add":
		t, err := s.loadTrack(ctx, e.Track)
		if err != nil || t.State != TrackLive {
			return nil, aerr(404, "not_found", "that track is not available")
		}
		if len(p.Tracks) >= MaxPlaylistSize {
			return nil, aerr(409, "playlist_full", "a playlist holds at most %d tracks", MaxPlaylistSize)
		}
		p.Tracks = append(p.Tracks, e.Track)
	case "remove":
		if e.Index < 0 || e.Index >= len(p.Tracks) || (e.Track != 0 && p.Tracks[e.Index] != e.Track) {
			return nil, aerr(409, "stale_edit", "the playlist changed; reload and try again")
		}
		p.Tracks = append(p.Tracks[:e.Index:e.Index], p.Tracks[e.Index+1:]...)
	case "move":
		if e.Index < 0 || e.Index >= len(p.Tracks) || e.To < 0 || e.To >= len(p.Tracks) || (e.Track != 0 && p.Tracks[e.Index] != e.Track) {
			return nil, aerr(409, "stale_edit", "the playlist changed; reload and try again")
		}
		t := p.Tracks[e.Index]
		rest := append(append([]int64(nil), p.Tracks[:e.Index]...), p.Tracks[e.Index+1:]...)
		p.Tracks = append(rest[:e.To:e.To], append([]int64{t}, rest[e.To:]...)...)
	case "rename":
		if p.Owner != acct.ID {
			return nil, errForbidden
		}
		n, ok := cleanText(e.Name, 80)
		if !ok || n == "" {
			return nil, aerr(400, "bad_name", "the name must be 1 to 80 characters")
		}
		p.Name = n
	default:
		return nil, aerr(400, "bad_edit", "op must be add, remove, move or rename")
	}
	if err := s.savePlaylist(ctx, p); err != nil {
		return nil, err
	}
	return s.viewPlaylistLocked(ctx, p, acct.ID, s.canHearExplicit(ctx, acct))
}

// SetCollaborator adds or removes a collaborator. Owner only.
func (s *Service) SetCollaborator(ctx context.Context, acct *Account, id, other int64, add bool) error {
	if e := s.requireMayTransact(acct); e != nil && add {
		return e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.loadPlaylist(ctx, id)
	if err != nil || p.Owner != acct.ID {
		return errNotFound
	}
	if _, err := s.loadAccount(ctx, other); err != nil {
		return aerr(404, "not_found", "no such account")
	}
	if add {
		if other == p.Owner || containsID(p.Collab, other) {
			return nil
		}
		if len(p.Collab) >= 20 {
			return aerr(409, "too_many_collaborators", "at most 20 collaborators")
		}
		p.Collab = append(p.Collab, other)
	} else {
		var next []int64
		for _, c := range p.Collab {
			if c != other {
				next = append(next, c)
			}
		}
		p.Collab = next
	}
	return s.savePlaylist(ctx, p)
}

// DeletePlaylist removes a playlist. Owner only.
func (s *Service) DeletePlaylist(ctx context.Context, acct *Account, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.loadPlaylist(ctx, id)
	if err != nil || p.Owner != acct.ID {
		return errNotFound
	}
	return s.st.Delete(ctx, fMusic, "Playlist", id)
}

// ---- likes

// Like marks a track as liked (id = hid(account|track)).
type Like struct {
	ID      int64 `rx:",id"`
	Account int64 `rx:"Account"`
	Track   int64 `rx:"Track"`
	Ms      int64 `rx:"Ms"`
}

func likeID(acct, track int64) int64 { return hid(fmt.Sprintf("like|%d|%d", acct, track)) }

// SetLike likes or unlikes a live track.
func (s *Service) SetLike(ctx context.Context, acct *Account, track int64, like bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if like {
		if t, err := s.loadTrack(ctx, track); err != nil || t.State != TrackLive {
			return errNotFound
		}
		return s.put(ctx, fMusic, "Like", likeID(acct.ID, track), &Like{ID: likeID(acct.ID, track), Account: acct.ID, Track: track, Ms: s.nowMs()}, nil)
	}
	return s.st.Delete(ctx, fMusic, "Like", likeID(acct.ID, track))
}

// Likes lists the live tracks the account liked, newest like first.
func (s *Service) Likes(ctx context.Context, acct *Account) ([]Track, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.st.List(ctx, fMusic, "Like")
	if err != nil {
		return nil, err
	}
	var ls []Like
	for _, r := range recs {
		var l Like
		if err := DecodeRecord(r.ID, r.Body, &l); err != nil {
			return nil, err
		}
		if l.Account == acct.ID {
			ls = append(ls, l)
		}
	}
	sort.Slice(ls, func(i, j int) bool { return ls[i].Ms > ls[j].Ms })
	out := []Track{}
	for _, l := range ls {
		if t, err := s.loadTrack(ctx, l.Track); err == nil && t.State == TrackLive {
			out = append(out, *t)
		}
	}
	return out, nil
}

// ---- access split, playback grants, plays

// Music tiers.
const (
	TierFree    = "free"
	TierPremium = "premium"
)

// MusicTier is premium with the Music, Tier 2 or bundle entitlement (all grant music:premium) and free otherwise.
func (s *Service) MusicTier(ctx context.Context, acct *Account) (string, error) {
	ok, err := s.HasEntitlement(ctx, acct.ID, EntMusic)
	if ok {
		return TierPremium, err
	}
	return TierFree, err
}

// PlayState is the free tier's running counters for one account.
type PlayState struct {
	ID          int64 `rx:",id"` // account id
	SinceAd     int   `rx:"SinceAd"`
	AdDueMs     int64 `rx:"AdDueMs"` // when an ad break was issued; 0 = none pending
	AdID        int64 `rx:"AdId"`
	SkipHour    int64 `rx:"SkipHour"`
	SkipsInHour int   `rx:"SkipsInHour"`
}

// PlayGrant is what the player gets to start a track.
type PlayGrant struct {
	Track     int64  `json:"track"`
	Tier      string `json:"tier"`
	StreamURL string `json:"streamUrl"`
	ExpiresMs int64  `json:"expiresMs"`
	SkipsLeft int    `json:"skipsLeft"` // -1 = unlimited
}

// AdBreak is returned (409 ad_break_required) when a free listener must watch an ad first.
type AdBreak struct {
	Ad        *AdView `json:"ad"`
	MinWaitMs int64   `json:"minWaitMs"`
}

func (s *Service) streamKey() []byte {
	h := sha256.Sum256(append([]byte("ra-music-stream|"), s.cfg.Secret...))
	return h[:]
}

func (s *Service) mintStream(acct, track, expMs int64) string {
	body := fmt.Sprintf("%d.%d.%d", acct, track, expMs)
	m := hmac.New(sha256.New, s.streamKey())
	m.Write([]byte(body))
	return base64.RawURLEncoding.EncodeToString([]byte(body)) + "." + hex.EncodeToString(m.Sum(nil)[:16])
}

// CheckStream validates a stream token and returns the track and account it was minted for.
func (s *Service) CheckStream(token string) (acct, track int64, err error) {
	i := strings.LastIndexByte(token, '.')
	if i < 0 {
		return 0, 0, errUnauthorized
	}
	raw, err := base64.RawURLEncoding.DecodeString(token[:i])
	if err != nil {
		return 0, 0, errUnauthorized
	}
	m := hmac.New(sha256.New, s.streamKey())
	m.Write(raw)
	if !hmac.Equal([]byte(hex.EncodeToString(m.Sum(nil)[:16])), []byte(token[i+1:])) {
		return 0, 0, errUnauthorized
	}
	parts := strings.Split(string(raw), ".")
	if len(parts) != 3 {
		return 0, 0, errUnauthorized
	}
	a, e1 := strconv.ParseInt(parts[0], 10, 64)
	t, e2 := strconv.ParseInt(parts[1], 10, 64)
	exp, e3 := strconv.ParseInt(parts[2], 10, 64)
	if e1 != nil || e2 != nil || e3 != nil || s.nowMs() >= exp {
		return 0, 0, errUnauthorized
	}
	return a, t, nil
}

// Play asks to start a track. Premium: always granted. Free: an ad break comes first once every
// FreeAdEvery tracks, but only when the store has an ad to show (no inventory, no break). The play
// is counted here (royalty-relevant counts cannot be turned off, SPEC §18).
func (s *Service) Play(ctx context.Context, acct *Account, track int64) (*PlayGrant, *AdBreak, error) {
	if err := s.paused(ctx, KillMusic); err != nil {
		return nil, nil, err
	}
	explicit := s.canHearExplicit(ctx, acct)
	tier, err := s.MusicTier(ctx, acct)
	if err != nil {
		return nil, nil, err
	}
	s.mu.Lock()
	t, err := s.loadTrack(ctx, track)
	if err != nil || t.State != TrackLive || (t.Explicit && !explicit) {
		s.mu.Unlock()
		return nil, nil, errNotFound
	}
	ps := PlayState{ID: acct.ID}
	if _, err := s.get(ctx, fMusic, "PlayState", acct.ID, &ps); err != nil {
		s.mu.Unlock()
		return nil, nil, err
	}
	s.mu.Unlock()
	if tier == TierFree && ps.SinceAd >= FreeAdEvery {
		if ps.AdDueMs == 0 {
			ad, err := s.ServeAd(ctx, acct, PlaceTop)
			if err != nil {
				return nil, nil, err
			}
			if ad != nil {
				s.mu.Lock()
				ps.AdDueMs, ps.AdID = s.nowMs(), ad.ID
				err := s.put(ctx, fMusic, "PlayState", acct.ID, &ps, nil)
				s.mu.Unlock()
				if err != nil {
					return nil, nil, err
				}
				return nil, &AdBreak{Ad: ad, MinWaitMs: AdBreakMinMs}, aerr(409, "ad_break_required", "watch the ad first")
			}
		} else {
			return nil, &AdBreak{MinWaitMs: AdBreakMinMs}, aerr(409, "ad_break_required", "watch the ad first")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ps.SinceAd++
	if err := s.put(ctx, fMusic, "PlayState", acct.ID, &ps, nil); err != nil {
		return nil, nil, err
	}
	if err := s.countPlayLocked(ctx, t, tier); err != nil {
		return nil, nil, err
	}
	exp := s.now().Add(streamTokenTTL).UnixMilli()
	g := &PlayGrant{Track: track, Tier: tier, StreamURL: fmt.Sprintf("/v1/music/stream/%s", s.mintStream(acct.ID, track, exp)), ExpiresMs: exp, SkipsLeft: -1}
	if tier == TierFree {
		g.SkipsLeft = s.skipsLeft(&ps)
	}
	return g, nil, nil
}

func (s *Service) skipsLeft(ps *PlayState) int {
	if ps.SkipHour != s.nowMs()/3_600_000 {
		return FreeSkipsPerHr
	}
	return FreeSkipsPerHr - ps.SkipsInHour
}

// AckAdBreak says the ad was shown. It is refused until at least AdBreakMinMs has passed since the
// break was issued (the server's clock, so a client cannot skip the wait).
func (s *Service) AckAdBreak(ctx context.Context, acct *Account) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ps PlayState
	if ok, err := s.get(ctx, fMusic, "PlayState", acct.ID, &ps); err != nil || !ok || ps.AdDueMs == 0 {
		return aerr(409, "no_ad_break", "there is no ad break to finish")
	}
	if s.nowMs()-ps.AdDueMs < AdBreakMinMs {
		return aerr(425, "ad_too_soon", "the ad has not finished yet")
	}
	ps.SinceAd, ps.AdDueMs, ps.AdID = 0, 0, 0
	return s.put(ctx, fMusic, "PlayState", acct.ID, &ps, nil)
}

// Skip counts a skip. Premium is unlimited; free is FreeSkipsPerHr per hour.
func (s *Service) Skip(ctx context.Context, acct *Account) (int, error) {
	tier, err := s.MusicTier(ctx, acct)
	if err != nil {
		return 0, err
	}
	if tier == TierPremium {
		return -1, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ps := PlayState{ID: acct.ID}
	if _, err := s.get(ctx, fMusic, "PlayState", acct.ID, &ps); err != nil {
		return 0, err
	}
	hour := s.nowMs() / 3_600_000
	if ps.SkipHour != hour {
		ps.SkipHour, ps.SkipsInHour = hour, 0
	}
	if ps.SkipsInHour >= FreeSkipsPerHr {
		return 0, aerr(429, "skip_limit", "the free plan allows %d skips an hour", FreeSkipsPerHr)
	}
	ps.SkipsInHour++
	return FreeSkipsPerHr - ps.SkipsInHour, s.put(ctx, fMusic, "PlayState", acct.ID, &ps, nil)
}

// OpenStream returns the audio of a live track for a valid stream token.
func (s *Service) OpenStream(ctx context.Context, token string) ([]byte, *Track, error) {
	_, track, err := s.CheckStream(token)
	if err != nil {
		return nil, nil, err
	}
	s.mu.Lock()
	t, err := s.loadTrack(ctx, track)
	s.mu.Unlock()
	if err != nil || t.State != TrackLive {
		return nil, nil, errNotFound
	}
	rc, err := s.st.PackGet(ctx, packMusic, t.Pack)
	if err != nil {
		return nil, nil, err
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, MaxTrackBytes+1))
	if err != nil {
		return nil, nil, err
	}
	return b, t, nil
}

// ---- play counts and royalty statements

// PlayCount is one track's plays in one UTC month for one tier.
type PlayCount struct {
	ID     int64  `rx:",id"`
	Track  int64  `rx:"Track"`
	Artist int64  `rx:"Artist"`
	Month  string `rx:"Month"` // 2026-10
	Tier   string `rx:"Tier"`
	Plays  int64  `rx:"Plays"`
}

func (s *Service) countPlayLocked(ctx context.Context, t *Track, tier string) error {
	month := s.now().UTC().Format("2006-01")
	id := hid(fmt.Sprintf("plays|%d|%s|%s", t.ID, month, tier))
	var c PlayCount
	if ok, err := s.get(ctx, fMusic, "PlayCount", id, &c); err != nil {
		return err
	} else if !ok {
		c = PlayCount{ID: id, Track: t.ID, Artist: t.Artist, Month: month, Tier: tier}
	}
	c.Plays++
	return s.put(ctx, fMusic, "PlayCount", id, &c, nil)
}

// ArtistPayout is one artist's share of a month's pool.
type ArtistPayout struct {
	Artist int64 `json:"artist"`
	Plays  int64 `json:"plays"`
	Cents  int64 `json:"cents"`
}

// Statement splits the artists' share (ArtistSharePct percent of poolCents, a proposal) over all
// plays in the month, pro rata by plays, with the leftover cents given out by largest remainder so
// the parts add up exactly. It is a calculator: it moves no money and the pool is supplied by the
// caller (music revenue is not separately accounted).
func (s *Service) Statement(ctx context.Context, staff *Account, month string, poolCents int64) ([]ArtistPayout, error) {
	if !staff.HasRole(RoleOwner) {
		return nil, errForbidden
	}
	if _, err := time.Parse("2006-01", month); err != nil {
		return nil, aerr(400, "bad_month", "month must look like 2026-10")
	}
	if poolCents < 0 || poolCents > 1_000_000_000_00 {
		return nil, aerr(400, "bad_pool", "pool is out of range")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.st.List(ctx, fMusic, "PlayCount")
	if err != nil {
		return nil, err
	}
	plays := map[int64]int64{}
	for _, r := range recs {
		var c PlayCount
		if err := DecodeRecord(r.ID, r.Body, &c); err != nil {
			return nil, err
		}
		if c.Month == month {
			plays[c.Artist] += c.Plays
		}
	}
	return Split(poolCents*ArtistSharePct/100, plays), nil
}

// Split divides total cents over weights by largest remainder; the result always sums to total
// when there is at least one weight.
func Split(total int64, weights map[int64]int64) []ArtistPayout {
	var sum int64
	ids := make([]int64, 0, len(weights))
	for id, w := range weights {
		if w > 0 {
			sum += w
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	out := make([]ArtistPayout, len(ids))
	if sum == 0 {
		return []ArtistPayout{}
	}
	type rem struct {
		i int
		r int64
	}
	var rems []rem
	var given int64
	for i, id := range ids {
		share := total * weights[id] / sum
		out[i] = ArtistPayout{Artist: id, Plays: weights[id], Cents: share}
		given += share
		rems = append(rems, rem{i, total * weights[id] % sum})
	}
	sort.SliceStable(rems, func(a, b int) bool { return rems[a].r > rems[b].r })
	for k := int64(0); k < total-given; k++ {
		out[rems[k%int64(len(rems))].i].Cents++
	}
	return out
}
