package racore

import (
	"io"
	"net/http"
	"strconv"
	"strings"
)

// Music routes. Everything is session-only (the web player); there are no Music profile tokens.
func (s *Service) musicRoutes(mux *http.ServeMux, pub func(string, apiHandler), ses func(string, bool, apiHandler)) {
	// artists
	ses("POST /v1/music/artist", true, s.hArtistApply)
	ses("GET /v1/music/artist", true, s.hArtistMine)
	ses("POST /v1/music/artist/selfie", true, s.hArtistSelfie)
	ses("POST /v1/music/artist/proof", true, s.hArtistProof)
	ses("GET /v1/music/artists/queue", true, s.hArtistQueue)
	ses("GET /v1/music/artists/{id}/proof", true, s.hArtistProofGet)
	ses("POST /v1/music/artists/{id}/decision", true, s.hArtistDecide)
	// catalog
	ses("POST /v1/music/albums", true, s.hAlbumCreate)
	ses("POST /v1/music/tracks", true, s.hTrackUpload)
	ses("POST /v1/music/tracks/{id}/takedown", true, s.hTrackTakedown)
	ses("GET /v1/music/search", true, s.hMusicSearch)
	ses("PUT /v1/music/tracks/{id}/like", true, s.hLikeSet)
	ses("DELETE /v1/music/tracks/{id}/like", true, s.hLikeDel)
	ses("GET /v1/music/likes", true, s.hLikes)
	// playlists
	ses("GET /v1/music/playlists", true, s.hPlaylists)
	ses("POST /v1/music/playlists", true, s.hPlaylistCreate)
	mux.HandleFunc("GET /v1/music/playlists/{id}", s.wrap(s.withOptionalPrincipal("store.read", s.hPlaylistGet)))
	ses("POST /v1/music/playlists/{id}/edit", true, s.hPlaylistEdit)
	ses("POST /v1/music/playlists/{id}/share", true, s.hPlaylistShare)
	ses("POST /v1/music/playlists/{id}/collaborators", true, s.hPlaylistCollab)
	ses("DELETE /v1/music/playlists/{id}", true, s.hPlaylistDelete)
	pub("GET /v1/music/shared/{token}", s.hPlaylistShared)
	// playback
	ses("POST /v1/music/play", true, s.hMusicPlay)
	ses("POST /v1/music/ad-ack", true, s.hMusicAdAck)
	ses("POST /v1/music/skip", true, s.hMusicSkip)
	pub("GET /v1/music/stream/{token}", s.hMusicStream)
	ses("GET /v1/music/statement", true, s.hMusicStatement)
	// rooms
	ses("POST /v1/music/rooms", true, s.hRoomCreate)
	ses("POST /v1/music/rooms/join", true, s.hRoomJoin)
	ses("GET /v1/music/rooms/{id}", true, s.hRoomState)
	mux.HandleFunc("GET /v1/music/rooms/{id}/ws", s.wrap(func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		s.Hub().ServeWS(w, r, id)
		return nil
	}))
}

func (s *Service) hArtistApply(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name   string `json:"name"`
		Bio    string `json:"bio"`
		Rights bool   `json:"rights"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	_, a := sessOf(r)
	art, err := s.ApplyArtist(r.Context(), a, in.Name, in.Bio, in.Rights)
	if err != nil {
		return err
	}
	writeJSON(w, 200, art)
	return nil
}

func (s *Service) hArtistMine(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	art, err := s.MyArtist(r.Context(), a)
	if err != nil {
		return err
	}
	writeJSON(w, 200, art)
	return nil
}

func (s *Service) hArtistSelfie(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	art, err := s.StartSelfie(r.Context(), a)
	if err != nil {
		return err
	}
	writeJSON(w, 200, art)
	return nil
}

func (s *Service) hArtistProof(w http.ResponseWriter, r *http.Request) error {
	data, v, err := readUpload(w, r, "proof", maxProofUpload)
	if err != nil {
		return err
	}
	_, a := sessOf(r)
	art, err := s.SubmitProof(r.Context(), a, v["distributorName"], data)
	if err != nil {
		return err
	}
	writeJSON(w, 200, art)
	return nil
}

func (s *Service) hArtistQueue(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	l, err := s.ArtistQueue(r.Context(), a)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"artists": l})
	return nil
}

func (s *Service) hArtistProofGet(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	_, a := sessOf(r)
	rc, mime, err := s.OpenArtistProof(r.Context(), a, id)
	if err != nil {
		return err
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, MaxProofBytes+1))
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store")
	serveMedia(w, r, mime, b)
	return nil
}

func (s *Service) hArtistDecide(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Approve  bool   `json:"approve"`
		Note     string `json:"note"`
		Override bool   `json:"overrideMismatch"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	_, a := sessOf(r)
	art, err := s.DecideArtist(r.Context(), a, id, in.Approve, in.Note, in.Override)
	if err != nil {
		return err
	}
	writeJSON(w, 200, art)
	return nil
}

func (s *Service) hAlbumCreate(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Title string `json:"title"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	_, a := sessOf(r)
	al, err := s.CreateAlbum(r.Context(), a, in.Title)
	if err != nil {
		return err
	}
	writeJSON(w, 200, al)
	return nil
}

func (s *Service) hTrackUpload(w http.ResponseWriter, r *http.Request) error {
	data, v, err := readUpload(w, r, "audio", maxTrackUpload)
	if err != nil {
		return err
	}
	dur, _ := strconv.ParseInt(v["durationMs"], 10, 64)
	album, _ := strconv.ParseInt(v["album"], 10, 64)
	_, a := sessOf(r)
	t, err := s.UploadTrackExplicit(r.Context(), a, v["title"], dur, album, data, v["explicit"] == "true")
	if err != nil {
		return err
	}
	writeJSON(w, 200, t)
	return nil
}

func (s *Service) hTrackTakedown(w http.ResponseWriter, r *http.Request) error {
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
	t, err := s.TakedownTrack(r.Context(), a, id, in.Reason)
	if err != nil {
		return err
	}
	writeJSON(w, 200, t)
	return nil
}

func (s *Service) hMusicSearch(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	l, err := s.SearchTracksFor(r.Context(), a, r.URL.Query().Get("q"), 25)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"tracks": l})
	return nil
}

func (s *Service) hLikeSet(w http.ResponseWriter, r *http.Request) error { return s.like(w, r, true) }
func (s *Service) hLikeDel(w http.ResponseWriter, r *http.Request) error { return s.like(w, r, false) }

func (s *Service) like(w http.ResponseWriter, r *http.Request, on bool) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	_, a := sessOf(r)
	if err := s.SetLike(r.Context(), a, id, on); err != nil {
		return err
	}
	writeJSON(w, 200, map[string]bool{"liked": on})
	return nil
}

func (s *Service) hLikes(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	l, err := s.Likes(r.Context(), a)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"tracks": l})
	return nil
}

func (s *Service) hPlaylists(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	l, err := s.MyPlaylists(r.Context(), a)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"playlists": l})
	return nil
}

func (s *Service) hPlaylistCreate(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Public      bool   `json:"public"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	_, a := sessOf(r)
	p, err := s.CreatePlaylist(r.Context(), a, in.Name, in.Description, in.Public)
	if err != nil {
		return err
	}
	writeJSON(w, 200, p)
	return nil
}

func (s *Service) hPlaylistGet(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	v, err := s.GetPlaylist(r.Context(), viewerOf(r), id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, v)
	return nil
}

func (s *Service) hPlaylistEdit(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in PlaylistEdit
	if err := decode(r, &in); err != nil {
		return err
	}
	_, a := sessOf(r)
	v, err := s.EditPlaylist(r.Context(), a, id, in)
	if err != nil {
		return err
	}
	writeJSON(w, 200, v)
	return nil
}

func (s *Service) hPlaylistShare(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Revoke bool `json:"revoke"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	_, a := sessOf(r)
	tok, err := s.SharePlaylist(r.Context(), a, id, in.Revoke)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]string{"shareToken": tok})
	return nil
}

func (s *Service) hPlaylistCollab(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Account int64 `json:"account"`
		Add     bool  `json:"add"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	_, a := sessOf(r)
	if err := s.SetCollaborator(r.Context(), a, id, in.Account, in.Add); err != nil {
		return err
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
	return nil
}

func (s *Service) hPlaylistDelete(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	_, a := sessOf(r)
	if err := s.DeletePlaylist(r.Context(), a, id); err != nil {
		return err
	}
	writeJSON(w, 200, map[string]bool{"deleted": true})
	return nil
}

func (s *Service) hPlaylistShared(w http.ResponseWriter, r *http.Request) error {
	v, err := s.GetSharedPlaylist(r.Context(), r.PathValue("token"))
	if err != nil {
		return err
	}
	writeJSON(w, 200, v)
	return nil
}

func (s *Service) hMusicPlay(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Track int64 `json:"track"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	_, a := sessOf(r)
	g, brk, err := s.Play(r.Context(), a, in.Track)
	if err != nil {
		if ae, ok := err.(*APIError); ok && ae.Code == "ad_break_required" {
			writeJSON(w, 409, map[string]interface{}{"error": ae.Code, "message": ae.Message, "adBreak": brk})
			return nil
		}
		return err
	}
	writeJSON(w, 200, g)
	return nil
}

func (s *Service) hMusicAdAck(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	if err := s.AckAdBreak(r.Context(), a); err != nil {
		return err
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
	return nil
}

func (s *Service) hMusicSkip(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	left, err := s.Skip(r.Context(), a)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]int{"skipsLeft": left})
	return nil
}

// hMusicStream serves audio for a signed, short-lived token. The audio is held in memory for the
// duration of the request so that Range requests (seeking) work; see STATUS.md.
func (s *Service) hMusicStream(w http.ResponseWriter, r *http.Request) error {
	b, t, err := s.OpenStream(r.Context(), r.PathValue("token"))
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "private, no-store")
	serveMedia(w, r, t.Mime, b)
	return nil
}

func (s *Service) hMusicStatement(w http.ResponseWriter, r *http.Request) error {
	pool, _ := strconv.ParseInt(r.URL.Query().Get("poolCents"), 10, 64)
	_, a := sessOf(r)
	l, err := s.Statement(r.Context(), a, strings.TrimSpace(r.URL.Query().Get("month")), pool)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"artistSharePct": ArtistSharePct, "payouts": l, "note": "a calculator, not a payout: no money moves"})
	return nil
}

func (s *Service) hRoomCreate(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	id, code, err := s.Hub().CreateRoom(a)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"id": id, "code": code})
	return nil
}

func (s *Service) hRoomJoin(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Code string `json:"code"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	_, a := sessOf(r)
	id, err := s.Hub().JoinByCode(a, in.Code)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"id": id})
	return nil
}

func (s *Service) hRoomState(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	_, a := sessOf(r)
	st, err := s.Hub().State(a, id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"state": st, "serverTimeMs": s.nowMs()})
	return nil
}
