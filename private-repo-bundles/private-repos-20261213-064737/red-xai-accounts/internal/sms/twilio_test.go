package sms

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestTwilioSend(t *testing.T) {
	var got *http.Request
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		_ = r.ParseForm()
		body = r.PostForm.Encode()
		w.WriteHeader(201)
		_, _ = w.Write([]byte(`{"sid":"SM1"}`))
	}))
	defer srv.Close()
	tw := NewTwilio("AC123", "tok-secret", "+15550001111")
	tw.BaseURL = srv.URL
	if err := tw.Send(context.Background(), "+15555550123", "Your code is 123456"); err != nil {
		t.Fatal(err)
	}
	u, p, ok := got.BasicAuth()
	if got.URL.Path != "/2010-04-01/Accounts/AC123/Messages.json" || !ok || u != "AC123" || p != "tok-secret" {
		t.Fatalf("request: %s %v", got.URL.Path, ok)
	}
	if !strings.Contains(body, "To=%2B15555550123") || !strings.Contains(body, "From=%2B15550001111") {
		t.Fatalf("body %s", body)
	}
	if strings.Contains(tw.String(), "tok-secret") {
		t.Fatal("String must not include the token")
	}
}

func TestTwilioFromEnv(t *testing.T) {
	t.Setenv("TWILIO_AUTH_TOKEN", "")
	if tw, err := TwilioFromEnv(); tw != nil || err != nil {
		t.Fatal("no token must give nil, nil (the fake is used)")
	}
	t.Setenv("TWILIO_AUTH_TOKEN", "tok-secret")
	t.Setenv("TWILIO_ACCOUNT_SID", "")
	t.Setenv("TWILIO_FROM", "")
	t.Setenv("TWILIO_FROM_NUMBER", "")
	t.Setenv("TWILIO_MESSAGING_SERVICE_SID", "")
	if _, err := TwilioFromEnv(); err != ErrTwilioNoSender {
		t.Fatalf("want ErrTwilioNoSender, got %v", err)
	}
	t.Setenv("TWILIO_FROM", "+15550001111") // alias
	tw, err := TwilioFromEnv()
	if err != nil || tw.From != "+15550001111" || tw.SID != DefaultTwilioAccountSID || strings.Contains(tw.String(), "tok-secret") {
		t.Fatalf("env provider (alias): %v %v", tw, err)
	}
	t.Setenv("TWILIO_FROM_NUMBER", "+15550002222") // canonical wins
	if tw, err = TwilioFromEnv(); err != nil || tw.From != "+15550002222" {
		t.Fatalf("env provider (canonical): %v %v", tw, err)
	}
}

// TestTwilioLive sends ONE real SMS, only when TWILIO_AUTH_TOKEN and TWILIO_TEST_TO are both set.
func TestTwilioLive(t *testing.T) {
	to := os.Getenv("TWILIO_TEST_TO")
	if to == "" || os.Getenv("TWILIO_AUTH_TOKEN") == "" {
		t.Skip("set TWILIO_AUTH_TOKEN and TWILIO_TEST_TO to send one real test SMS")
	}
	tw, err := TwilioFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	n, err := Normalize(to)
	if err != nil {
		t.Fatal(err)
	}
	if err := tw.Send(context.Background(), n, "Red-XAI Accounts test message. No action needed."); err != nil {
		t.Fatal(err)
	}
}

func TestTwilioErrorRedactsToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		_, _ = w.Write([]byte(`{"message":"bad tok-secret"}`))
	}))
	defer srv.Close()
	tw := NewTwilio("AC123", "tok-secret", "+15550001111")
	tw.BaseURL = srv.URL
	err := tw.Send(context.Background(), "+15555550123", "x")
	if err == nil || strings.Contains(err.Error(), "tok-secret") {
		t.Fatalf("err %v", err)
	}
}
