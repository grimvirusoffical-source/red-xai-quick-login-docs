package racore

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type hubEnv struct {
	*musEnv
	srv    *httptest.Server
	path   string // WebSocket path pattern; the default is the test mux
	t1, t2 *Track
}

func newHubEnv(t *testing.T) *hubEnv {
	m := newMusEnv(t)
	h := &hubEnv{musEnv: m, path: "/ws/%d"}
	mux := http.NewServeMux()
	mux.HandleFunc("/ws/", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/ws/"), 10, 64)
		m.svc.Hub().ServeWS(w, r, id)
	})
	h.srv = httptest.NewServer(mux)
	t.Cleanup(h.srv.Close)
	ada := m.artist("ada@e.com", "Ada Lovelace")
	h.t1, _ = m.svc.UploadTrack(m.ctx, ada, "One", 60000, 0, mediatestMP3())
	h.t2, _ = m.svc.UploadTrack(m.ctx, ada, "Two", 90000, 0, mediatestMP3())
	return h
}

func (h *hubEnv) token(email string) string {
	h.t.Helper()
	res, err := h.svc.Login(h.ctx, LoginInput{Email: email, Password: testPW, IP: "198.51.100.7"})
	h.must(err)
	if res.Step != StepOK {
		h.t.Fatalf("step %s", res.Step)
	}
	return res.Token
}

type wsc struct {
	t    *testing.T
	conn *websocket.Conn
}

func (h *hubEnv) dial(room int64, token string) *wsc {
	h.t.Helper()
	u := "ws" + strings.TrimPrefix(h.srv.URL, "http") + fmt.Sprintf(h.path, room)
	c, _, err := websocket.DefaultDialer.Dial(u, nil)
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { c.Close() })
	w := &wsc{t: h.t, conn: c}
	w.send(roomMsg{Type: "auth", Token: token})
	return w
}

func (w *wsc) send(m roomMsg) {
	w.t.Helper()
	if err := w.conn.WriteJSON(m); err != nil {
		w.t.Fatal(err)
	}
}

// next reads the next message of a type (skipping others, e.g. member counts).
func (w *wsc) next(typ string) roomOut {
	w.t.Helper()
	w.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		var o roomOut
		if err := w.conn.ReadJSON(&o); err != nil {
			w.t.Fatalf("waiting for %s: %v", typ, err)
		}
		if o.Type == typ {
			return o
		}
	}
}

// until reads state messages until one satisfies ok.
func (w *wsc) until(what string, ok func(*RoomState) bool) roomOut {
	w.t.Helper()
	for i := 0; i < 20; i++ {
		o := w.next("state")
		if o.State != nil && ok(o.State) {
			return o
		}
	}
	w.t.Fatalf("never saw %s", what)
	return roomOut{}
}

func (w *wsc) closedWith() int {
	w.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		if _, _, err := w.conn.ReadMessage(); err != nil {
			if ce, ok := err.(*websocket.CloseError); ok {
				return ce.Code
			}
			return -1
		}
	}
}

func TestPositionAt(t *testing.T) {
	st := RoomState{PositionMs: 5000, Playing: true, ServerTimeMs: 1000}
	if st.PositionAt(4000) != 8000 || st.PositionAt(500) != 4500 {
		t.Fatal("playing math")
	}
	st.Playing = false
	if st.PositionAt(99999) != 5000 {
		t.Fatal("paused must not move")
	}
	if (RoomState{PositionMs: 0, Playing: true, ServerTimeMs: 1000}).PositionAt(0) != 0 {
		t.Fatal("negative position")
	}
}

// Simulated, not measured: five listeners get the same state after different network delays and
// estimate the server clock with an error of up to 80 ms each way. Their computed positions stay
// within 200 ms of each other. (Real audio output latency is not part of this.)
func TestSyncWithSimulatedJitter(t *testing.T) {
	st := RoomState{Track: 1, PositionMs: 12_000, Playing: true, ServerTimeMs: 1_000_000}
	delays := []int64{5, 40, 90, 150, 220}   // when each client receives the state (ms after it was sent)
	clockErr := []int64{-80, 30, 0, 80, -40} // each client's error estimating the server clock offset
	var lo, hi int64 = 1 << 60, -1
	renderAt := int64(1_003_000) // true server time when everyone checks where the music is
	for i := range delays {
		// the client's local clock reads true server time + (offset error), so its estimate is off by clockErr
		est := renderAt + clockErr[i]
		p := st.PositionAt(est)
		if p < lo {
			lo = p
		}
		if p > hi {
			hi = p
		}
		_ = delays[i] // late arrival changes nothing: the state carries its own timestamp
	}
	if hi-lo > 200 {
		t.Fatalf("listeners differ by %d ms", hi-lo)
	}
}

func TestRoomLifecycleOverWebSocket(t *testing.T) {
	h := newHubEnv(t)
	hostA := h.user("host@e.com")
	hub := h.svc.Hub()
	id, code, err := hub.CreateRoom(hostA)
	h.must(err)
	hostTok := h.token("host@e.com")
	host := h.dial(id, hostTok)
	st := host.next("state")
	if st.You != hostA.ID || st.State.HostID != hostA.ID || st.Code != code || st.State.Playing {
		t.Fatalf("%+v", st)
	}
	// five listeners join with the code
	var guests []*wsc
	for i := 0; i < 5; i++ {
		email := fmt.Sprintf("g%d@e.com", i)
		a := h.user(email)
		rid, err := hub.JoinByCode(a, strings.ToLower(code)) // codes are case-insensitive
		h.must(err)
		if rid != id {
			t.Fatal("wrong room")
		}
		g := h.dial(id, h.token(email))
		g.next("state")
		guests = append(guests, g)
	}
	// the host plays track 1 from 5 s: everyone gets the same authoritative state
	host.send(roomMsg{Type: "play", Track: h.t1.ID, PositionMs: 5000})
	var rev int64
	for i, g := range append([]*wsc{host}, guests...) {
		s := g.next("state")
		if s.State.Track != h.t1.ID || !s.State.Playing || s.State.PositionMs != 5000 || s.State.ServerTimeMs == 0 {
			t.Fatalf("client %d: %+v", i, s.State)
		}
		if rev != 0 && s.State.Rev != rev {
			t.Fatal("clients disagree on the revision")
		}
		rev = s.State.Rev
	}
	// a non-host cannot control
	guests[0].send(roomMsg{Type: "pause"})
	if e := guests[0].next("error"); e.Code != "not_host" {
		t.Fatal(e)
	}
	// pause freezes at the right spot after 7 s pass
	h.clk.Advance(7 * time.Second)
	host.send(roomMsg{Type: "pause"})
	s := guests[2].until("pause", func(st *RoomState) bool { return !st.Playing })
	if s.State.PositionMs != 12000 {
		t.Fatalf("paused at %d", s.State.PositionMs)
	}
	// seek is clamped; queue and next work; unknown track refused
	host.send(roomMsg{Type: "seek", PositionMs: 9_999_999})
	s = guests[1].until("clamped seek", func(st *RoomState) bool { return st.PositionMs == 60000 })
	host.send(roomMsg{Type: "queue", Track: 987654})
	if e := host.next("error"); e.Code != "track_unavailable" {
		t.Fatal(e)
	}
	host.send(roomMsg{Type: "queue", Track: h.t2.ID})
	host.send(roomMsg{Type: "next"})
	s = guests[4].until("next track", func(st *RoomState) bool { return st.Track == h.t2.ID })
	if s.State.Track != h.t2.ID || !s.State.Playing || s.State.PositionMs != 0 || len(s.State.Queue) != 0 {
		t.Fatalf("%+v", s.State)
	}
	host.send(roomMsg{Type: "bogus"})
	if e := host.next("error"); e.Code != "bad_message" {
		t.Fatal(e)
	}
	// ping/pong gives the clock offset
	guests[3].send(roomMsg{Type: "ping", T: 42})
	if p := guests[3].next("pong"); p.T != 42 || p.ServerTimeMs != h.clk.Now().UnixMilli() {
		t.Fatalf("%+v", p)
	}
	// late joiner sees the current position, not the start
	h.clk.Advance(20 * time.Second)
	late := h.user("late@e.com")
	_, err = hub.JoinByCode(late, code)
	h.must(err)
	lc := h.dial(id, h.token("late@e.com"))
	ls := lc.next("state")
	if got := ls.State.PositionAt(ls.ServerTimeMs); got != 20000 {
		t.Fatalf("late joiner would start at %d", got)
	}
	// reconnect: the host drops and comes back and is still the host
	host.conn.Close()
	host2 := h.dial(id, hostTok)
	hs := host2.next("state")
	if hs.State.HostID != hostA.ID || hs.State.Track != h.t2.ID {
		t.Fatalf("%+v", hs.State)
	}
	host2.send(roomMsg{Type: "pause"})
	host2.next("state")
	// the snapshot API agrees, and outsiders get nothing
	snap, err := hub.State(hostA, id)
	h.must(err)
	if snap.Playing {
		t.Fatal("snapshot out of date")
	}
	if _, err := hub.State(h.user("out@e.com"), id); err == nil {
		t.Fatal("outsider read a room")
	}
}

func TestRoomAutoAdvanceWhenTrackEnds(t *testing.T) {
	h := newHubEnv(t)
	hostA := h.user("host@e.com")
	hub := h.svc.Hub()
	id, _, _ := hub.CreateRoom(hostA)
	host := h.dial(id, h.token("host@e.com"))
	host.next("state")
	host.send(roomMsg{Type: "queue", Track: h.t2.ID})
	host.next("state")
	host.send(roomMsg{Type: "play", Track: h.t1.ID, PositionMs: 50000})
	host.next("state")
	h.clk.Advance(15 * time.Second) // track 1 is 60 s: it ended 5 s ago, track 2 has been going 5 s
	s, err := hub.State(hostA, id)
	h.must(err)
	if s.Track != h.t2.ID || !s.Playing || s.PositionAt(h.clk.Now().UnixMilli()) != 5000 || len(s.Queue) != 0 {
		t.Fatalf("%+v", s)
	}
	h.clk.Advance(time.Hour) // nothing left: stops at the end
	s, _ = hub.State(hostA, id)
	if s.Playing || s.PositionMs != 90000 {
		t.Fatalf("%+v", s)
	}
}

func TestRoomSecurity(t *testing.T) {
	h := newHubEnv(t)
	hostA := h.user("host@e.com")
	hub := h.svc.Hub()
	id, _, _ := hub.CreateRoom(hostA)
	dialRaw := func(origin string) (*websocket.Conn, *http.Response, error) {
		hdr := http.Header{}
		if origin != "" {
			hdr.Set("Origin", origin)
		}
		return websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(h.srv.URL, "http")+fmt.Sprintf("/ws/%d", id), hdr)
	}
	// cross-origin browsers are refused
	if _, resp, err := dialRaw("https://evil.example"); err == nil || resp == nil || resp.StatusCode != 403 {
		t.Fatalf("cross-origin upgrade not refused: %v", err)
	}
	// wrong first message / bad token / token not in the URL
	for _, first := range []roomMsg{{Type: "play", Track: 1}, {Type: "auth", Token: "ra_sess_nope"}, {Type: "auth", Token: ""}} {
		c, _, err := dialRaw("")
		if err != nil {
			t.Fatal(err)
		}
		c.WriteJSON(first)
		w := &wsc{t: t, conn: c}
		if code := w.closedWith(); code != 4401 {
			t.Fatalf("%+v closed with %d", first, code)
		}
		c.Close()
	}
	// signed in but never joined with the code
	h.user("stranger@e.com")
	w := h.dial(id, h.token("stranger@e.com"))
	if c := w.closedWith(); c != 4403 {
		t.Fatalf("stranger closed with %d", c)
	}
	// an unknown room is a 404, a wrong code is not found
	if _, err := hub.JoinByCode(hostA, "NOPE"); err == nil {
		t.Fatal("bad code accepted")
	}
	resp, _ := http.Get(h.srv.URL + "/ws/99999")
	if resp.StatusCode != 404 {
		t.Fatal(resp.StatusCode)
	}
}

func TestRoomCapacity(t *testing.T) {
	h := newHubEnv(t)
	hostA := h.user("host@e.com")
	hub := h.svc.Hub()
	id, code, _ := hub.CreateRoom(hostA)
	// the allow-list caps at MaxRoomMembers
	var first *Account
	for i := 1; i < MaxRoomMembers; i++ {
		a := h.user(fmt.Sprintf("m%d@e.com", i))
		if first == nil {
			first = a
		}
		if _, err := hub.JoinByCode(a, code); err != nil {
			t.Fatalf("member %d: %v", i, err)
		}
	}
	over := h.user("over@e.com")
	_, err := hub.JoinByCode(over, code)
	wantCode(t, err, 409, "room_full")
	// someone already in can join again
	if _, err := hub.JoinByCode(first, code); err != nil {
		t.Fatal(err)
	}
	_ = id
}

func TestRoomsExpireWhenEmpty(t *testing.T) {
	h := newHubEnv(t)
	hostA := h.user("host@e.com")
	hub := h.svc.Hub()
	_, code, _ := hub.CreateRoom(hostA)
	h.clk.Advance(11 * time.Minute)
	if _, _, err := hub.CreateRoom(hostA); err != nil { // creating sweeps
		t.Fatal(err)
	}
	if _, err := hub.JoinByCode(h.user("late@e.com"), code); err == nil {
		t.Fatal("empty room survived 11 minutes")
	}
}

var _ = json.Marshal
