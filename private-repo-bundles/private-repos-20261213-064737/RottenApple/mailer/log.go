package mailer

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// FileLog appends events as JSON lines to a file (mode 0600). This is the bounce/error log.
type FileLog struct {
	mu   sync.Mutex
	path string
}

// NewFileLog creates the directory (0700) if needed.
func NewFileLog(path string) (*FileLog, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return &FileLog{path: path}, nil
}

func (l *FileLog) Record(e Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.OpenFile(l.path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	b, _ := json.Marshal(e)
	_, _ = f.Write(append(b, '\n'))
}

// MemLog keeps events in memory (tests, and an owner-panel view of recent failures).
type MemLog struct {
	mu   sync.Mutex
	list []Event
}

func (l *MemLog) Record(e Event) { l.mu.Lock(); l.list = append(l.list, e); l.mu.Unlock() }

// Events returns a copy.
func (l *MemLog) Events() []Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]Event(nil), l.list...)
}

// Sender is what products depend on: a real Mailer or the development LogSender.
type Sender interface {
	Send(ctx context.Context, m Message) error
}

// LogSender writes messages to a log function and sends NOTHING. It is the development default.
type LogSender struct {
	Logf func(format string, a ...interface{})
}

func (l LogSender) Send(_ context.Context, m Message) error {
	if l.Logf == nil {
		return fmt.Errorf("log sender has no log function")
	}
	l.Logf("DEV EMAIL - NOT SENT to=%s subject=%q\n%s", m.To, m.Subject, m.Body)
	return nil
}
