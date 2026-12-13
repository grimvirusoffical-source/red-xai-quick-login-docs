package launcher

import (
	"errors"
	"sync"
	"time"
)

// Window signals (SPEC §10.3): a rail button sends window.exitRequested / minimizeRequested /
// fullscreenRequested to an app that claimed the window service, and waits for window.ack. No ack
// within Timeout (5 s) and the launcher offers to do it anyway ("Force quit").

// WindowKind is one of the three signals.
type WindowKind string

const (
	WinExit       WindowKind = "exit"
	WinMinimize   WindowKind = "minimize"
	WinFullscreen WindowKind = "fullscreen"
)

// Method is the event name an app receives.
func (k WindowKind) Method() string { return "window." + string(k) + "Requested" }

// Valid reports whether k is one of the three.
func (k WindowKind) Valid() bool { return k == WinExit || k == WinMinimize || k == WinFullscreen }

// WindowOutcome is what the chrome should do next.
type WindowOutcome string

const (
	// OutcomeDirect: the app did not claim the window, so the launcher performs the action itself.
	OutcomeDirect WindowOutcome = "direct"
	// OutcomeAcked: the app handled the request (for exit: it is closing itself).
	OutcomeAcked WindowOutcome = "acked"
	// OutcomeTimedOut: no ack in time; show Force Quit / Minimize anyway.
	OutcomeTimedOut WindowOutcome = "timeout"
)

// WindowCoordinator matches requests to acks. Send delivers an event to the running app and reports
// whether it could (false if the app is not connected).
type WindowCoordinator struct {
	Timeout time.Duration
	Send    func(app, method string, params map[string]interface{}) bool
	After   func(time.Duration) <-chan time.Time // injectable clock for tests

	mu      sync.Mutex
	claimed map[string]bool
	pending map[string]chan struct{} // request id -> ack
	seq     int
}

// ErrUnknownRequest is returned for an ack that matches nothing waiting (late, duplicate or forged).
var ErrUnknownRequest = errors.New("no such pending window request")

// Claim records that the app handles window signals itself.
func (w *WindowCoordinator) Claim(app string) {
	w.mu.Lock()
	if w.claimed == nil {
		w.claimed = map[string]bool{}
	}
	w.claimed[app] = true
	w.mu.Unlock()
}

// Release forgets the claim (the app disconnected).
func (w *WindowCoordinator) Release(app string) {
	w.mu.Lock()
	delete(w.claimed, app)
	w.mu.Unlock()
}

func reqKey(app, id string) string { return app + "/" + id }

// Ack is window.ack from the app.
func (w *WindowCoordinator) Ack(app, id string) error {
	w.mu.Lock()
	ch, ok := w.pending[reqKey(app, id)]
	if ok {
		delete(w.pending, reqKey(app, id))
	}
	w.mu.Unlock()
	if !ok {
		return ErrUnknownRequest
	}
	close(ch)
	return nil
}

// Request is called when a rail button is pressed. It blocks for at most Timeout.
func (w *WindowCoordinator) Request(app string, kind WindowKind) (WindowOutcome, error) {
	if !kind.Valid() {
		return "", errors.New("unknown window action")
	}
	w.mu.Lock()
	if !w.claimed[app] {
		w.mu.Unlock()
		return OutcomeDirect, nil
	}
	if w.pending == nil {
		w.pending = map[string]chan struct{}{}
	}
	w.seq++
	id := string(kind) + "-" + itoa(w.seq)
	ch := make(chan struct{})
	w.pending[reqKey(app, id)] = ch
	w.mu.Unlock()

	if w.Send == nil || !w.Send(app, kind.Method(), map[string]interface{}{"id": id}) {
		w.mu.Lock()
		delete(w.pending, reqKey(app, id))
		w.mu.Unlock()
		return OutcomeDirect, nil
	}
	to := w.Timeout
	if to == 0 {
		to = 5 * time.Second
	}
	after := w.After
	if after == nil {
		after = time.After
	}
	select {
	case <-ch:
		return OutcomeAcked, nil
	case <-after(to):
		w.mu.Lock()
		delete(w.pending, reqKey(app, id))
		w.mu.Unlock()
		return OutcomeTimedOut, nil
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
