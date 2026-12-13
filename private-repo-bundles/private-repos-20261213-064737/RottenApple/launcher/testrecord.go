package launcher

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"time"
)

// C17: the launcher records test sessions for tester builds. When an invited tester starts a tester
// build (its signed receipt says tester and names the store's build id), the launcher opens a test
// session with heartbeats on (QA B13's strict rule), sends a heartbeat at the interval ra-core asks for
// while the app runs, and ends the session when the app exits. Recording never stops the app: a store
// that is down or refuses (not an accepted tester, analytics opted out, session already open) only
// leaves a note on the run.

// TestRecorder is the store side of recording (StoreClient implements it).
type TestRecorder interface {
	StartTestSession(ctx context.Context, storeBuild int64) (*TestSessionRef, error)
	TestHeartbeat(ctx context.Context, s *TestSessionRef) error
	EndTestSession(ctx context.Context, s *TestSessionRef) error
}

// TestSessionRef is an open test session.
type TestSessionRef struct {
	ID          int64         `json:"id"`
	Ticket      string        `json:"-"`
	HeartbeatMs int64         `json:"heartbeatMs"`
	Every       time.Duration `json:"-"`
}

func (c *StoreClient) postAccept(ctx context.Context, path string, body, out interface{}) error {
	resp, err := c.req(ctx, "POST", path, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 && resp.StatusCode != 201 {
		return c.readErr(resp)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

func (c *StoreClient) StartTestSession(ctx context.Context, storeBuild int64) (*TestSessionRef, error) {
	var out struct {
		Session struct {
			ID int64 `json:"id"`
		} `json:"session"`
		Ticket      string `json:"ticket"`
		HeartbeatMs int64  `json:"heartbeatMs"`
	}
	if err := c.postAccept(ctx, "/v1/test-sessions", map[string]interface{}{"buildId": storeBuild, "device": c.DeviceID, "heartbeats": true}, &out); err != nil {
		return nil, err
	}
	return &TestSessionRef{ID: out.Session.ID, Ticket: out.Ticket, HeartbeatMs: out.HeartbeatMs}, nil
}

func (c *StoreClient) TestHeartbeat(ctx context.Context, s *TestSessionRef) error {
	return c.postAccept(ctx, fmt.Sprintf("/v1/test-sessions/%d/heartbeat", s.ID), map[string]string{"ticket": s.Ticket}, nil)
}

func (c *StoreClient) EndTestSession(ctx context.Context, s *TestSessionRef) error {
	return c.postAccept(ctx, fmt.Sprintf("/v1/test-sessions/%d/end", s.ID), map[string]string{"ticket": s.Ticket}, nil)
}

// testRecording runs beside one launch.
type testRecording struct {
	mu   sync.Mutex
	ref  *TestSessionRef
	note string
	stop chan struct{}
	done chan struct{}
}

func (r *testRecording) setNote(n string) {
	r.mu.Lock()
	r.note = n
	r.mu.Unlock()
}

// Note says how recording went ("" = not a tester build).
func (r *testRecording) Note() string {
	if r == nil {
		return ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.note
}

func startTestRecording(rec TestRecorder, storeBuild int64) *testRecording {
	tr := &testRecording{stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(tr.done)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		ref, err := rec.StartTestSession(ctx, storeBuild)
		cancel()
		if err != nil {
			tr.setNote("test hours not recorded: " + err.Error())
			<-tr.stop
			return
		}
		every := time.Duration(ref.HeartbeatMs) * time.Millisecond
		if ref.Every > 0 {
			every = ref.Every
		}
		if every <= 0 {
			every = time.Minute
		}
		tr.mu.Lock()
		tr.ref = ref
		tr.note = fmt.Sprintf("recording test session %d", ref.ID)
		tr.mu.Unlock()
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				if err := rec.TestHeartbeat(ctx, ref); err != nil {
					tr.setNote(fmt.Sprintf("test session %d: heartbeat failed: %v", ref.ID, err))
				}
				cancel()
			case <-tr.stop:
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				if err := rec.EndTestSession(ctx, ref); err != nil {
					tr.setNote(fmt.Sprintf("test session %d: could not end it: %v", ref.ID, err))
				} else {
					tr.setNote(fmt.Sprintf("test session %d recorded", ref.ID))
				}
				cancel()
				return
			}
		}
	}()
	return tr
}

// end stops recording and waits for the end call (bounded by its timeout).
func (r *testRecording) end() {
	if r == nil {
		return
	}
	select {
	case <-r.stop:
	default:
		close(r.stop)
	}
	<-r.done
}
