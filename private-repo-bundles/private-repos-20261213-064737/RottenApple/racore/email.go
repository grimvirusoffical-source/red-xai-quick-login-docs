package racore

import (
	"context"
	"fmt"
	"strings"
	"sync"
)

// SupportEmail and DiscordURL are shown in the store, the launcher and in messages.
const (
	SupportEmail = "support@infected-nation.com"
	DiscordURL   = "https://discord.gg/8ESRPHcu2"
)

// Email is one message to one address.
type Email struct {
	To      string
	Subject string
	Body    string
}

// EmailSender delivers email. A real implementation (SMTP, or a provider's API) is NOT built: it needs
// a mail provider and a sending domain, which are Josh's decision (docs/NEEDS_JOSH.md). Until then the only
// implementations are LogSender (development) and RecordingSender (tests).
type EmailSender interface {
	Send(ctx context.Context, m Email) error
}

// LogSender writes each message to a log function instead of sending it. DEVELOPMENT ONLY: nothing is
// emailed, and the body (which can hold a recovery cancel secret) goes into the log, so ra-core refuses it
// with --production.
type LogSender struct {
	Logf func(format string, a ...interface{})
}

func (l LogSender) Send(_ context.Context, m Email) error {
	if l.Logf == nil {
		return fmt.Errorf("log sender has no log function")
	}
	l.Logf("DEV EMAIL - NOT SENT to=%s subject=%q\n%s", m.To, m.Subject, m.Body)
	return nil
}

// RecordingSender keeps messages in memory, for tests.
type RecordingSender struct {
	mu   sync.Mutex
	list []Email
	Err  error
}

func (r *RecordingSender) Send(_ context.Context, m Email) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Err != nil {
		return r.Err
	}
	r.list = append(r.list, m)
	return nil
}

// Sent returns what was sent so far.
func (r *RecordingSender) Sent() []Email {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Email(nil), r.list...)
}

// EmailNotifier turns notices into email through an EmailSender. It plugs into Config.Notifier.
type EmailNotifier struct {
	Sender  EmailSender
	Support string // the support address printed in every message
}

var noticeSubjects = map[string]string{
	"recovery.requested": "Someone asked to recover your Red-XAI Account",
	"recovery.cancelled": "An account recovery request was cancelled",
	"recovery.completed": "Your Red-XAI Account was recovered",
	"recovery.code_used": "A recovery code was used on your account",
	"sanction.applied":   "Your Red-XAI Account was limited",
}

// Notify renders and sends the notice. The cancel secret is included only for "recovery.requested".
func (n EmailNotifier) Notify(ctx context.Context, no Notice) error {
	if n.Sender == nil {
		return fmt.Errorf("no email sender configured")
	}
	if no.Email == "" || strings.ContainsAny(no.Email, "\r\n") {
		return fmt.Errorf("notice has no usable address")
	}
	subj := noticeSubjects[no.Kind]
	if subj == "" {
		subj = "A notice about your Red-XAI Account"
	}
	var b strings.Builder
	b.WriteString(no.Detail + "\n\n")
	if no.Kind == "recovery.requested" && no.CancelToken != "" {
		b.WriteString("If this was not you, cancel it with this code: " + no.CancelToken + "\n\n")
	}
	support := n.Support
	if support == "" {
		support = "support@infected-nation.com"
	}
	b.WriteString("Questions: " + support + "\n")
	return n.Sender.Send(ctx, Email{To: no.Email, Subject: subj, Body: b.String()})
}

// SanctionEmail renders the message a person gets when an owner or the automatic rules limit their account.
// It is plain words: what happened, why, until when, the reference, and how to appeal.
func SanctionEmail(to string, sn *Sanction, appealURL, support string) Email {
	until := "until an owner lifts it"
	if sn.EndsMs != 0 {
		until = "until " + endText(sn.EndsMs)
	}
	body := fmt.Sprintf("Your Red-XAI Account or device was limited (%s), %s.\n\nReason: %s\nReference: S-%d\n\nIf you think this is a mistake you can appeal: %s\nOr write to %s and quote the reference.\n",
		sn.Kind, until, sn.Reason, sn.ID, appealURL, support)
	return Email{To: to, Subject: "Your Red-XAI Account was limited (S-" + itoa(sn.ID) + ")", Body: body}
}
