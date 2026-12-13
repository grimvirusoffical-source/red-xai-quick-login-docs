// Package sms is the seam for phone 2FA. Twilio (twilio.go) is used when TWILIO_ACCOUNT_SID, TWILIO_AUTH_TOKEN
// and TWILIO_FROM are set; otherwise Fake records codes in memory (tests, --dev) and never sends anything.
package sms

import (
	"context"
	"errors"
	"strings"
	"sync"
)

// Provider sends one text message.
type Provider interface {
	Send(ctx context.Context, phone, text string) error
}

// Fake keeps the last message per phone. FAKE: nothing is sent.
type Fake struct {
	mu   sync.Mutex
	last map[string]string
	Logf func(string, ...any)
}

func (f *Fake) Send(_ context.Context, phone, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.last == nil {
		f.last = map[string]string{}
	}
	f.last[phone] = text
	if f.Logf != nil {
		f.Logf("sms (FAKE provider, NOT SENT) to %s: %s", Mask(phone), text)
	}
	return nil
}

// Last returns the last text "sent" to phone.
func (f *Fake) Last(phone string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.last[phone]
}

// ErrUnavailable means no SMS sender is configured in production, so text-message codes cannot be sent.
var ErrUnavailable = errors.New("sms: text-message codes are not available (no Twilio sender configured)")

// Unavailable is the production provider when Twilio has no sender (TWILIO_FROM_NUMBER /
// TWILIO_MESSAGING_SERVICE_SID unset): every send fails cleanly with ErrUnavailable. Nothing is logged or sent,
// so codes never reach the logs. Authenticator-app 2FA is unaffected.
type Unavailable struct{}

func (Unavailable) Send(context.Context, string, string) error { return ErrUnavailable }

// ErrBadPhone is a number that is not E.164.
var ErrBadPhone = errors.New("enter the phone number in international format, e.g. +15555550123")

// Normalize accepts "+<country><number>" with optional spaces, dashes, dots and parentheses: 8 to 15 digits.
func Normalize(p string) (string, error) {
	p = strings.TrimSpace(p)
	if !strings.HasPrefix(p, "+") {
		return "", ErrBadPhone
	}
	var b strings.Builder
	b.WriteByte('+')
	for _, r := range p[1:] {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == ' ' || r == '-' || r == '.' || r == '(' || r == ')':
		default:
			return "", ErrBadPhone
		}
	}
	n := b.Len() - 1
	if n < 8 || n > 15 || b.String()[1] == '0' {
		return "", ErrBadPhone
	}
	return b.String(), nil
}

// Mask shows the country prefix and the last 4 digits.
func Mask(p string) string {
	if len(p) < 7 {
		return "***"
	}
	return p[:2] + strings.Repeat("*", len(p)-6) + p[len(p)-4:]
}
