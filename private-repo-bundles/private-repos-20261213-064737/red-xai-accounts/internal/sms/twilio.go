package sms

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// DefaultTwilioAccountSID is Red-XAI's Twilio account SID (an identifier, not a secret). TWILIO_ACCOUNT_SID
// overrides it.
const DefaultTwilioAccountSID = "AC_REDACTED_ACCOUNT_SID"

// Twilio sends codes through the Twilio Programmable Messaging API (Messages.json). The auth token comes from
// TWILIO_AUTH_TOKEN and is never logged. The sender is TWILIO_FROM_NUMBER (an E.164 number; TWILIO_FROM is
// accepted as an alias) or TWILIO_MESSAGING_SERVICE_SID.
type Twilio struct {
	SID, token, From string
	MessagingService string
	BaseURL          string // default https://api.twilio.com
	HTTP             *http.Client
	Logf             func(string, ...any)
}

// ErrTwilioNoSender means the auth token is set but neither TWILIO_FROM nor TWILIO_MESSAGING_SERVICE_SID is.
var ErrTwilioNoSender = errors.New("sms: TWILIO_AUTH_TOKEN is set but TWILIO_FROM_NUMBER / TWILIO_MESSAGING_SERVICE_SID is not")

// FromNumberEnv returns TWILIO_FROM_NUMBER, falling back to the alias TWILIO_FROM.
func FromNumberEnv() string {
	if v := os.Getenv("TWILIO_FROM_NUMBER"); v != "" {
		return v
	}
	return os.Getenv("TWILIO_FROM")
}

// TwilioFromEnv returns a Twilio provider when TWILIO_AUTH_TOKEN is set, or (nil, nil) when it is absent (the
// caller then uses Fake).
func TwilioFromEnv() (*Twilio, error) {
	tok := os.Getenv("TWILIO_AUTH_TOKEN")
	if tok == "" {
		return nil, nil
	}
	sid := os.Getenv("TWILIO_ACCOUNT_SID")
	if sid == "" {
		sid = DefaultTwilioAccountSID
	}
	t := NewTwilio(sid, tok, FromNumberEnv())
	t.MessagingService = os.Getenv("TWILIO_MESSAGING_SERVICE_SID")
	if t.From == "" && t.MessagingService == "" {
		return nil, ErrTwilioNoSender
	}
	return t, nil
}

// NewTwilio builds the provider.
func NewTwilio(sid, token, from string) *Twilio {
	return &Twilio{SID: sid, token: token, From: from, BaseURL: "https://api.twilio.com", HTTP: &http.Client{Timeout: 15 * time.Second}}
}

// String never includes the auth token.
func (t *Twilio) String() string {
	if t.From == "" {
		return "Twilio{account=" + t.SID + " messagingService}"
	}
	return "Twilio{account=" + t.SID + " from=" + Mask(t.From) + "}"
}

// Send posts one message.
func (t *Twilio) Send(ctx context.Context, phone, text string) error {
	form := url.Values{"To": {phone}, "Body": {text}}
	if t.MessagingService != "" {
		form.Set("MessagingServiceSid", t.MessagingService)
	} else {
		form.Set("From", t.From)
	}
	u := strings.TrimRight(t.BaseURL, "/") + "/2010-04-01/Accounts/" + url.PathEscape(t.SID) + "/Messages.json"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(t.SID, t.token)
	res, err := t.HTTP.Do(req)
	if err != nil {
		return errors.New("sms: Twilio request failed")
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	if res.StatusCode/100 != 2 {
		msg := strings.ReplaceAll(string(b), t.token, "[redacted]")
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return fmt.Errorf("sms: Twilio returned %d: %s", res.StatusCode, msg)
	}
	if t.Logf != nil {
		t.Logf("sms: sent to %s via Twilio", Mask(phone))
	}
	return nil
}
