package racore

import (
	"context"
	"strings"
	"testing"
)

func TestEmailNotifierAndLogSender(t *testing.T) {
	rec := &RecordingSender{}
	n := EmailNotifier{Sender: rec}
	ctx := context.Background()
	if err := n.Notify(ctx, Notice{Kind: "recovery.requested", Email: "a@example.com", Detail: "A request was made.", CancelToken: "SECRET123"}); err != nil {
		t.Fatal(err)
	}
	if err := n.Notify(ctx, Notice{Kind: "recovery.completed", Email: "a@example.com", Detail: "Done.", CancelToken: "SECRET123"}); err != nil {
		t.Fatal(err)
	}
	got := rec.Sent()
	if len(got) != 2 || !strings.Contains(got[0].Body, "SECRET123") || strings.Contains(got[1].Body, "SECRET123") {
		t.Fatalf("the cancel secret belongs only in the recovery request: %+v", got)
	}
	if !strings.Contains(got[0].Body, "support@infected-nation.com") {
		t.Fatal("support address missing")
	}
	// refuses header injection and a missing sender, so recovery fails closed instead of staying silent
	if err := n.Notify(ctx, Notice{Kind: "x", Email: "a@example.com\r\nBcc: evil@example.com"}); err == nil {
		t.Fatal("address with a line break accepted")
	}
	if err := (EmailNotifier{}).Notify(ctx, Notice{Email: "a@example.com"}); err == nil {
		t.Fatal("no sender accepted")
	}
	var logged string
	ls := LogSender{Logf: func(f string, a ...interface{}) { logged = f }}
	if err := ls.Send(ctx, Email{To: "a@example.com"}); err != nil || !strings.Contains(logged, "NOT SENT") {
		t.Fatalf("%v %q", err, logged)
	}
	if (LogSender{}).Send(ctx, Email{}) == nil {
		t.Fatal("a log sender with no log function must fail loudly")
	}
	m := SanctionEmail("a@example.com", &Sanction{ID: 7, Kind: "full", Reason: "fraud", EndsMs: 0}, "https://store.example/#/appeal", "support@infected-nation.com")
	if !strings.Contains(m.Body, "S-7") || !strings.Contains(m.Body, "appeal") || !strings.Contains(m.Subject, "S-7") {
		t.Fatalf("%+v", m)
	}
}

func TestRecoveryUsesTheEmailNotifier(t *testing.T) {
	rec := &RecordingSender{}
	e := newEnv(t, func(c *Config) { c.Notifier = EmailNotifier{Sender: rec} })
	a := e.user("mail@example.com")
	e.svc.notify(e.ctx, Notice{Kind: "recovery.code_used", AccountID: a.ID, Email: a.Email, Detail: "used"})
	if s := rec.Sent(); len(s) != 1 || s[0].To != a.Email {
		t.Fatalf("%+v", s)
	}
}
