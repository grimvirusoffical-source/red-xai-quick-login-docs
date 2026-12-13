package racore

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Listen-live rooms (SPEC §16.5): several people hear the same track in sync, the host controls
// play, pause, seek and skip. The server is the clock: it keeps {track, positionMs, playing,
// serverTimeMs, hostId} and every client computes where the music should be from that state and the
// clock offset it measured with ping/pong (see RoomState.PositionAt). Clients correct drift
// themselves.
//
// Rooms live in this process's memory (not in RedX), so a restart ends every room, and there is
// one process only. SPEC's rooms.red-xai-db-qs TTL design is not used. Room size cap is 50.

// RoomState is the authoritative playback state of a room.
type RoomState struct {
	Track        int64   `json:"track"`
	PositionMs   int64   `json:"positionMs"` // position at ServerTimeMs
	Playing      bool    `json:"playing"`
	ServerTimeMs int64   `json:"serverTimeMs"`
	HostID       int64   `json:"hostId"`
	Queue        []int64 `json:"queue"`
	Rev          int64   `json:"rev"`
}

// PositionAt is where the music should be at a server time.
func (st RoomState) PositionAt(serverNowMs int64) int64 {
	if !st.Playing {
		return st.PositionMs
	}
	p := st.PositionMs + (serverNowMs - st.ServerTimeMs)
	if p < 0 {
		p = 0
	}
	return p
}

type roomClient struct {
	acct int64
	conn *websocket.Conn
	out  chan []byte
}

// Room is one listening room.
type Room struct {
	ID      int64
	Code    string
	mu      sync.Mutex
	state   RoomState
	allowed map[int64]bool
	clients map[*roomClient]bool
	emptyAt time.Time
	durMs   int64 // duration of the current track, for lazy auto-advance
}

// Hub holds the rooms.
type Hub struct {
	s      *Service
	mu     sync.Mutex
	rooms  map[int64]*Room
	byCode map[string]*Room
	nextID int64
}

func (s *Service) hubLocked() *Hub {
	s.hubOnce.Do(func() { s.hub = &Hub{s: s, rooms: map[int64]*Room{}, byCode: map[string]*Room{}, nextID: 1} })
	return s.hub
}

// Hub returns the service's room hub.
func (s *Service) Hub() *Hub { return s.hubLocked() }

var codeEnc = base32.NewEncoding("ABCDEFGHJKLMNPQRSTUVWXYZ23456789").WithPadding(base32.NoPadding)

func (h *Hub) sweepLocked(now time.Time) {
	for id, r := range h.rooms {
		r.mu.Lock()
		dead := len(r.clients) == 0 && !r.emptyAt.IsZero() && now.Sub(r.emptyAt) > 10*time.Minute
		r.mu.Unlock()
		if dead {
			delete(h.rooms, id)
			delete(h.byCode, r.Code)
		}
	}
}

// CreateRoom makes a room with the account as host.
func (h *Hub) CreateRoom(acct *Account) (id int64, code string, err error) {
	var b [5]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0, "", err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sweepLocked(h.s.now())
	if len(h.rooms) >= 1000 {
		return 0, "", aerr(503, "too_many_rooms", "too many rooms are open; try again later")
	}
	code = codeEnc.EncodeToString(b[:])
	r := &Room{ID: h.nextID, Code: code, allowed: map[int64]bool{acct.ID: true}, clients: map[*roomClient]bool{}, emptyAt: h.s.now(),
		state: RoomState{HostID: acct.ID, Queue: []int64{}, ServerTimeMs: h.s.nowMs()}}
	h.nextID++
	h.rooms[r.ID] = r
	h.byCode[code] = r
	return r.ID, code, nil
}

// JoinByCode lets an account into a room (it still has to connect over WebSocket).
func (h *Hub) JoinByCode(acct *Account, code string) (int64, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r, ok := h.byCode[strings.ToUpper(strings.TrimSpace(code))]
	if !ok {
		return 0, errNotFound
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.allowed[acct.ID] && len(r.allowed) >= MaxRoomMembers {
		return 0, aerr(409, "room_full", "this room is full")
	}
	r.allowed[acct.ID] = true
	return r.ID, nil
}

// State returns a snapshot (with lazy advance) for a member.
func (h *Hub) State(acct *Account, id int64) (RoomState, error) {
	h.mu.Lock()
	r, ok := h.rooms[id]
	h.mu.Unlock()
	if !ok {
		return RoomState{}, errNotFound
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.allowed[acct.ID] {
		return RoomState{}, errNotFound
	}
	h.advanceLocked(r)
	return r.state, nil
}

// advanceLocked moves to the next queued track when the current one has run its declared length.
func (h *Hub) advanceLocked(r *Room) {
	for r.state.Playing && r.durMs > 0 && r.state.PositionAt(h.s.nowMs()) >= r.durMs {
		if len(r.state.Queue) == 0 {
			r.state.Playing, r.state.PositionMs, r.state.ServerTimeMs = false, r.durMs, h.s.nowMs()
			r.state.Rev++
			return
		}
		over := r.state.PositionAt(h.s.nowMs()) - r.durMs
		next := r.state.Queue[0]
		r.state.Queue = r.state.Queue[1:]
		t, err := h.s.GetTrack(context.Background(), next)
		if err != nil {
			continue
		}
		r.state.Track, r.state.PositionMs, r.state.ServerTimeMs = next, over, h.s.nowMs()
		r.durMs = t.DurationMs
		r.state.Rev++
	}
}

type roomMsg struct {
	Type       string `json:"type"`
	Token      string `json:"token,omitempty"`
	Track      int64  `json:"track,omitempty"`
	PositionMs int64  `json:"positionMs,omitempty"`
	T          int64  `json:"t,omitempty"`
}

type roomOut struct {
	Type         string     `json:"type"`
	State        *RoomState `json:"state,omitempty"`
	ServerTimeMs int64      `json:"serverTimeMs,omitempty"`
	T            int64      `json:"t,omitempty"`
	Code         string     `json:"code,omitempty"`
	Members      int        `json:"members,omitempty"`
	You          int64      `json:"you,omitempty"`
}

var upgrader = websocket.Upgrader{ReadBufferSize: 4096, WriteBufferSize: 4096, HandshakeTimeout: 10 * time.Second} // default CheckOrigin: same origin only

// ServeWS upgrades a request and runs one member's connection. The first message must be
// {"type":"auth","token":"<session token>"}: browsers cannot set headers on a WebSocket, and the
// token must not travel in the URL.
func (h *Hub) ServeWS(w http.ResponseWriter, r *http.Request, id int64) {
	h.mu.Lock()
	room, ok := h.rooms[id]
	h.mu.Unlock()
	if !ok {
		writeJSON(w, 404, errNotFound)
		return
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	conn.SetReadLimit(4096)
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var first roomMsg
	if err := conn.ReadJSON(&first); err != nil || first.Type != "auth" {
		conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4401, "auth first"), time.Now().Add(time.Second))
		return
	}
	sess, acct, err := h.s.SessionFromToken(r.Context(), first.Token)
	if err != nil || sess.Step != StepOK {
		conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4401, "unauthorized"), time.Now().Add(time.Second))
		return
	}
	cl := &roomClient{acct: acct.ID, conn: conn, out: make(chan []byte, 16)}
	room.mu.Lock()
	if !room.allowed[acct.ID] {
		room.mu.Unlock()
		conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4403, "join with the room code first"), time.Now().Add(time.Second))
		return
	}
	if len(room.clients) >= MaxRoomMembers {
		room.mu.Unlock()
		conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4409, "room full"), time.Now().Add(time.Second))
		return
	}
	room.clients[cl] = true
	h.advanceLocked(room)
	hello := roomOut{Type: "state", State: &room.state, ServerTimeMs: h.s.nowMs(), Code: room.Code, Members: len(room.clients), You: acct.ID}
	b, _ := json.Marshal(hello)
	cl.out <- b
	h.broadcastLocked(room, "members")
	room.mu.Unlock()

	done := make(chan struct{})
	go func() { // writer
		defer close(done)
		tick := time.NewTicker(20 * time.Second)
		defer tick.Stop()
		for {
			select {
			case m, ok := <-cl.out:
				if !ok {
					return
				}
				conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
				if err := conn.WriteMessage(websocket.TextMessage, m); err != nil {
					return
				}
			case <-tick.C:
				conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
				if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
					return
				}
			}
		}
	}()
	defer func() {
		room.mu.Lock()
		delete(room.clients, cl)
		if len(room.clients) == 0 {
			room.emptyAt = h.s.now()
		}
		h.broadcastLocked(room, "members")
		room.mu.Unlock()
		close(cl.out)
		<-done
	}()
	conn.SetPongHandler(func(string) error { conn.SetReadDeadline(time.Now().Add(60 * time.Second)); return nil })
	for {
		conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		var m roomMsg
		if err := conn.ReadJSON(&m); err != nil {
			return
		}
		h.handle(room, cl, m)
	}
}

func (h *Hub) send(cl *roomClient, v roomOut) {
	b, _ := json.Marshal(v)
	select {
	case cl.out <- b:
	default: // a client that cannot keep up misses this message; the next state message resyncs it
	}
}

// broadcastLocked sends the state (or just a member count) to everyone. Caller holds room.mu.
func (h *Hub) broadcastLocked(r *Room, kind string) {
	st := r.state
	for c := range r.clients {
		out := roomOut{Type: "state", State: &st, ServerTimeMs: h.s.nowMs(), Members: len(r.clients)}
		if kind == "members" {
			out.Type = "members"
			out.State = nil
		}
		h.send(c, out)
	}
}

func (h *Hub) handle(r *Room, cl *roomClient, m roomMsg) {
	if m.Type == "ping" { // anyone may measure the clock offset
		h.send(cl, roomOut{Type: "pong", T: m.T, ServerTimeMs: h.s.nowMs()})
		return
	}
	if m.Type == "state" {
		r.mu.Lock()
		h.advanceLocked(r)
		h.send(cl, roomOut{Type: "state", State: &r.state, ServerTimeMs: h.s.nowMs(), Members: len(r.clients)})
		r.mu.Unlock()
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if cl.acct != r.state.HostID {
		h.send(cl, roomOut{Type: "error", Code: "not_host"})
		return
	}
	h.advanceLocked(r)
	now := h.s.nowMs()
	switch m.Type {
	case "play": // start (or resume) a track
		if m.Track != 0 {
			t, err := h.s.GetTrack(context.Background(), m.Track)
			if err != nil {
				h.send(cl, roomOut{Type: "error", Code: "track_unavailable"})
				return
			}
			r.state.Track, r.durMs = m.Track, t.DurationMs
			r.state.PositionMs = clampPos(m.PositionMs, t.DurationMs)
		} else if r.state.Track == 0 {
			h.send(cl, roomOut{Type: "error", Code: "nothing_to_play"})
			return
		}
		r.state.Playing, r.state.ServerTimeMs = true, now
	case "pause":
		r.state.PositionMs, r.state.Playing, r.state.ServerTimeMs = r.state.PositionAt(now), false, now
	case "seek":
		r.state.PositionMs, r.state.ServerTimeMs = clampPos(m.PositionMs, r.durMs), now
	case "queue":
		if len(r.state.Queue) >= 200 {
			h.send(cl, roomOut{Type: "error", Code: "queue_full"})
			return
		}
		if _, err := h.s.GetTrack(context.Background(), m.Track); err != nil {
			h.send(cl, roomOut{Type: "error", Code: "track_unavailable"})
			return
		}
		r.state.Queue = append(r.state.Queue, m.Track)
	case "next":
		if len(r.state.Queue) == 0 {
			r.state.Playing, r.state.PositionMs, r.state.ServerTimeMs = false, 0, now
			break
		}
		next := r.state.Queue[0]
		r.state.Queue = r.state.Queue[1:]
		t, err := h.s.GetTrack(context.Background(), next)
		if err != nil {
			h.send(cl, roomOut{Type: "error", Code: "track_unavailable"})
			return
		}
		r.state.Track, r.durMs, r.state.PositionMs, r.state.Playing, r.state.ServerTimeMs = next, t.DurationMs, 0, true, now
	default:
		h.send(cl, roomOut{Type: "error", Code: "bad_message"})
		return
	}
	r.state.Rev++
	h.broadcastLocked(r, "state")
}

func clampPos(p, dur int64) int64 {
	if p < 0 {
		return 0
	}
	if dur > 0 && p > dur {
		return dur
	}
	return p
}
