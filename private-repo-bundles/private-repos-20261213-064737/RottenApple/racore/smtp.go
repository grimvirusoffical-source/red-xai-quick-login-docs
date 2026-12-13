package racore

import (
	"context"

	"rottenapple/mailer"
)

// SMTPSender sends racore email through the shared mailer package (real SMTP over TLS; password only from
// the SUPPORT_EMAIL_PASSWORD environment variable). See docs/EMAIL.md.
type SMTPSender struct {
	M *mailer.Mailer
}

func (s SMTPSender) Send(ctx context.Context, m Email) error {
	return s.M.Send(ctx, mailer.Message{To: m.To, Subject: m.Subject, Body: m.Body, Template: "racore"})
}
