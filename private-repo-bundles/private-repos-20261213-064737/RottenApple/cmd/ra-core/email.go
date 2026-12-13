package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"rottenapple/mailer"
)

type smtpFlags struct {
	host, security, user, from, fromName, logFile string
	port                                          int
}

func (f *smtpFlags) register(fs *flag.FlagSet) {
	d := mailer.DefaultInfectedNation()
	fs.StringVar(&f.host, "smtp-host", "", "send real email through this SMTP server (infected-nation.com: smtp.gmail.com). Password ONLY from SUPPORT_EMAIL_PASSWORD")
	fs.IntVar(&f.port, "smtp-port", 0, "SMTP port (default 587 for starttls, 465 for tls)")
	fs.StringVar(&f.security, "smtp-security", "starttls", "starttls or tls (there is no plaintext mode)")
	fs.StringVar(&f.user, "smtp-user", d.Username, "SMTP user name")
	fs.StringVar(&f.from, "smtp-from", d.From, "sender address")
	fs.StringVar(&f.fromName, "smtp-from-name", "Rotten Apple Support", "sender display name")
	fs.StringVar(&f.logFile, "smtp-log", "", "bounce/error log (JSON lines, recipients masked)")
}

func (f *smtpFlags) mailer() (*mailer.Mailer, error) {
	m, err := mailer.New(mailer.Config{Host: f.host, Port: f.port, Security: f.security, Username: f.user, From: f.from, FromName: f.fromName})
	if err != nil {
		return nil, err
	}
	if f.logFile != "" {
		l, err := mailer.NewFileLog(f.logFile)
		if err != nil {
			return nil, err
		}
		m.Log = l
	}
	return m, nil
}

// emailTest sends exactly one test message and prints the outcome (never the password).
func emailTest(args []string) error {
	fs := flag.NewFlagSet("email-test", flag.ExitOnError)
	var sf smtpFlags
	sf.register(fs)
	to := fs.String("to", "", "recipient (one address)")
	fs.Parse(args)
	if sf.host == "" {
		sf.host = mailer.DefaultInfectedNation().Host
	}
	if *to == "" {
		return errors.New("--to is required")
	}
	m, err := sf.mailer()
	if err != nil {
		return err
	}
	msg, err := mailer.DefaultTemplates().Render("test", *to, map[string]interface{}{"Product": "Rotten Apple",
		"Detail": "Sent by `ra-core email-test` at " + time.Now().UTC().Format(time.RFC3339) + "."})
	if err != nil {
		return err
	}
	c := m.Config()
	fmt.Printf("sending one test message via %s:%d (%s) from %s to %s\n", c.Host, c.Port, c.Security, c.From, *to)
	if err := m.Send(context.Background(), msg); err != nil {
		return fmt.Errorf("not sent: %w", err)
	}
	fmt.Fprintln(os.Stdout, "sent: the server accepted the message (250)")
	return nil
}
