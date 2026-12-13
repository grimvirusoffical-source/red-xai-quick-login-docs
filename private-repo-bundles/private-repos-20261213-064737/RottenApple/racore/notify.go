package racore

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Notice is a message ra-core wants delivered to an account holder out of band (their email on
// file). Rotten Apple has no mail sender yet: the Notifier interface is the seam, and the only
// implementations in this repo are RecordingNotifier (tests) and the local outbox in cmd/ra-core.
//
// CancelToken is set only on "recovery.requested". It is delivered ONLY through the Notifier,
// never returned to the person who made the request, so someone who knows the password but not
// the mailbox cannot cancel the owner's warning.
type Notice struct {
	Kind        string
	AccountID   int64
	Email       string
	Detail      string
	CancelToken string
	AtMs        int64
}

// Notifier delivers notices. Implementations must be safe for concurrent use.
type Notifier interface {
	Notify(ctx context.Context, n Notice) error
}

// RecordingNotifier keeps every notice in memory. For tests and local development only.
type RecordingNotifier struct {
	mu   sync.Mutex
	list []Notice
	Err  error // when set, Notify fails with it (to test the "never silent" behaviour)
}

func (r *RecordingNotifier) Notify(_ context.Context, n Notice) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Err != nil {
		return r.Err
	}
	r.list = append(r.list, n)
	return nil
}

// Notices returns a copy of everything recorded.
func (r *RecordingNotifier) Notices() []Notice {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Notice(nil), r.list...)
}

// Last returns the newest notice of the kind, if any.
func (r *RecordingNotifier) Last(kind string) (Notice, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.list) - 1; i >= 0; i-- {
		if r.list[i].Kind == kind {
			return r.list[i], true
		}
	}
	return Notice{}, false
}

// IdentityVerifier reports the stored identity-verification result for an account (SPEC §6.1).
// ID verification is not built (D3); with no verifier configured recovery requests show
// IDCheck "unavailable" to the owner who decides.
type IdentityVerifier interface {
	// IDStatus returns "verified" or "not_verified".
	IDStatus(ctx context.Context, account int64) (string, error)
}

// notify sends a notice and logs (never returns) a failure. Used for notices that follow an action
// that has already happened.
func (s *Service) notify(ctx context.Context, n Notice) bool {
	if s.cfg.Notifier == nil {
		return false
	}
	n.AtMs = s.nowMs()
	if err := s.cfg.Notifier.Notify(ctx, n); err != nil {
		s.cfg.Logf("notice %s for account %d was not delivered: %v", n.Kind, n.AccountID, err)
		return false
	}
	return true
}

// FileOutbox is a local stand-in for email: every notice becomes one JSON file in Dir (mode 0600,
// directory 0700). NOTHING IS SENT. It exists so recovery can run on a developer machine, where
// a person reads the "email" from the directory. The file for "recovery.requested" contains the
// cancel secret, exactly as a real email would, so protect the directory like a mailbox.
type FileOutbox struct{ dir string }

// NewFileOutbox creates the directory if needed.
func NewFileOutbox(dir string) (*FileOutbox, error) {
	if dir == "" {
		return nil, fmt.Errorf("outbox directory is required")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &FileOutbox{dir: dir}, nil
}

// Notify writes the notice. A failure is returned, so recovery refuses to start when the
// "mailbox" is unwritable (the warning must be deliverable).
func (o *FileOutbox) Notify(_ context.Context, n Notice) error {
	if n.AtMs == 0 {
		n.AtMs = time.Now().UnixMilli()
	}
	var r [6]byte
	if _, err := rand.Read(r[:]); err != nil {
		return err
	}
	name := fmt.Sprintf("%013d-%s-%x.json", n.AtMs, strings.NewReplacer("/", "_", "\\", "_", "..", "_").Replace(n.Kind), r)
	b, err := json.MarshalIndent(map[string]interface{}{"note": "LOCAL OUTBOX: this message was NOT emailed to anyone", "to": n.Email, "kind": n.Kind,
		"detail": n.Detail, "cancelToken": n.CancelToken, "atMs": n.AtMs, "account": n.AccountID}, "", " ")
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(o.dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
