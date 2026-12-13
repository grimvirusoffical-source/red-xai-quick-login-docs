package mail

import (
	"context"
	"log"
	"sync"
)

// Sender is what the accounts service needs: one plain-text message to one address.
type Sender interface {
	Send(ctx context.Context, msg Message) error
}

// SMTPSender adapts Mailer (support@infected-nation.com via Google Workspace, password from env only).
type SMTPSender struct{ M *Mailer }

func (s SMTPSender) Send(ctx context.Context, msg Message) error { return s.M.Send(ctx, msg) }

// LogSender is the --dev sender: it logs that a message would be sent, recipient masked. With ShowBody (dev
// only) it logs the body so links can be followed locally. Nothing leaves the machine.
type LogSender struct {
	Logf     func(string, ...any)
	ShowBody bool
}

func (l LogSender) Send(_ context.Context, msg Message) error {
	f := l.Logf
	if f == nil {
		f = log.Printf
	}
	if l.ShowBody {
		f("mail (dev, NOT SENT) to %s: %s\n%s", Mask(msg.To), msg.Subject, msg.Body)
	} else {
		f("mail (dev, NOT SENT) to %s: %s [%s]", Mask(msg.To), msg.Subject, msg.Template)
	}
	return nil
}

// Memory records messages (tests).
type Memory struct {
	mu   sync.Mutex
	Msgs []Message
}

func (m *Memory) Send(_ context.Context, msg Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Msgs = append(m.Msgs, msg)
	return nil
}

// Last returns the last message sent to addr.
func (m *Memory) Last(addr string) (Message, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.Msgs) - 1; i >= 0; i-- {
		if m.Msgs[i].To == addr {
			return m.Msgs[i], true
		}
	}
	return Message{}, false
}
