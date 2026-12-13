package launcher

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Notifications (SPEC §10.5). The rules live here: the app must have declared the service, the user must
// have granted it, text is short and plain, and there is a rate limit. Delivery to the operating system
// (the background helper with a WebSocket to the store) is NOT built; OSNotifier is the seam.

// Notification is one message from an app.
type Notification struct {
	ID    string `json:"id"`
	App   string `json:"app"`
	Title string `json:"title"`
	Body  string `json:"body"`
	AtMs  int64  `json:"atMs"` // 0 = now
}

// OSNotifier shows a notification (macOS: UNUserNotificationCenter; Windows: toast).
type OSNotifier interface {
	Show(n Notification) error
}

var (
	ErrNotGranted  = errors.New("the user has not allowed notifications from this app")
	ErrNotifyLimit = errors.New("too many notifications")
	ErrBadNotify   = errors.New("notification rejected")
)

// Notifications is the broker.
type Notifications struct {
	OS      OSNotifier
	Now     func() time.Time
	Granted func(app string) bool // the user's per-app permission
	// PerHour caps notifications per app (default 6); MaxScheduled caps pending ones (default 20).
	PerHour, MaxScheduled int

	mu    sync.Mutex
	sent  map[string][]time.Time
	sched map[string]Notification // key app/id
}

func (n *Notifications) now() time.Time {
	if n.Now != nil {
		return n.Now()
	}
	return time.Now()
}

func checkText(title, body string) error {
	title, body = strings.TrimSpace(title), strings.TrimSpace(body)
	if title == "" || len([]rune(title)) > 64 || len([]rune(body)) > 240 {
		return fmt.Errorf("%w: title 1-64 characters, body up to 240", ErrBadNotify)
	}
	for _, r := range title + body {
		if r < 0x20 && r != '\n' {
			return fmt.Errorf("%w: control characters", ErrBadNotify)
		}
	}
	return nil
}

// Send shows one now, subject to permission and the hourly limit.
func (n *Notifications) Send(app, title, body string) error {
	if n.Granted == nil || !n.Granted(app) {
		return ErrNotGranted
	}
	if err := checkText(title, body); err != nil {
		return err
	}
	lim := n.PerHour
	if lim <= 0 {
		lim = 6
	}
	now := n.now()
	n.mu.Lock()
	if n.sent == nil {
		n.sent = map[string][]time.Time{}
	}
	recent := n.sent[app][:0:0]
	for _, t := range n.sent[app] {
		if now.Sub(t) < time.Hour {
			recent = append(recent, t)
		}
	}
	if len(recent) >= lim {
		n.sent[app] = recent
		n.mu.Unlock()
		return ErrNotifyLimit
	}
	n.sent[app] = append(recent, now)
	n.mu.Unlock()
	if n.OS == nil {
		return errors.New("no notification delivery on this computer (the OS helper is not built)")
	}
	return n.OS.Show(Notification{App: app, Title: strings.TrimSpace(title), Body: strings.TrimSpace(body), AtMs: now.UnixMilli()})
}

// Schedule queues one for later (up to 30 days ahead). Re-using an id replaces it.
func (n *Notifications) Schedule(app, id, title, body string, at time.Time) error {
	if n.Granted == nil || !n.Granted(app) {
		return ErrNotGranted
	}
	if err := checkText(title, body); err != nil {
		return err
	}
	if id == "" || len(id) > 64 {
		return fmt.Errorf("%w: id", ErrBadNotify)
	}
	now := n.now()
	if at.Before(now) || at.After(now.Add(30*24*time.Hour)) {
		return fmt.Errorf("%w: time must be within the next 30 days", ErrBadNotify)
	}
	max := n.MaxScheduled
	if max <= 0 {
		max = 20
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.sched == nil {
		n.sched = map[string]Notification{}
	}
	k := app + "/" + id
	if _, replacing := n.sched[k]; !replacing {
		c := 0
		for key := range n.sched {
			if strings.HasPrefix(key, app+"/") {
				c++
			}
		}
		if c >= max {
			return ErrNotifyLimit
		}
	}
	n.sched[k] = Notification{ID: id, App: app, Title: strings.TrimSpace(title), Body: strings.TrimSpace(body), AtMs: at.UnixMilli()}
	return nil
}

// Cancel removes a scheduled notification.
func (n *Notifications) Cancel(app, id string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	k := app + "/" + id
	_, ok := n.sched[k]
	delete(n.sched, k)
	return ok
}

// Due delivers scheduled notifications whose time has come (permission is re-checked: revoking it
// drops them) and returns how many were shown. The helper process calls this on a timer.
func (n *Notifications) Due() int {
	now := n.now().UnixMilli()
	n.mu.Lock()
	var due []Notification
	for k, s := range n.sched {
		if s.AtMs <= now {
			due = append(due, s)
			delete(n.sched, k)
		}
	}
	n.mu.Unlock()
	sort.Slice(due, func(i, j int) bool { return due[i].AtMs < due[j].AtMs })
	shown := 0
	for _, s := range due {
		if n.Granted != nil && n.Granted(s.App) && n.OS != nil && n.OS.Show(s) == nil {
			shown++
		}
	}
	return shown
}

// Pending lists scheduled ones for an app.
func (n *Notifications) Pending(app string) []Notification {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []Notification
	for k, s := range n.sched {
		if strings.HasPrefix(k, app+"/") {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AtMs < out[j].AtMs })
	return out
}
