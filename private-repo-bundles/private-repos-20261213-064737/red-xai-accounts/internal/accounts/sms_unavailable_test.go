package accounts

import (
	"context"
	"testing"

	"github.com/grimvirusoffical-source/red-xai-accounts/internal/sms"
)

// With no Twilio sender in production the provider is sms.Unavailable: choosing phone 2FA is refused cleanly
// (no account is created) and authenticator-app 2FA still works.
func TestSMSUnavailableRefusesPhoneKeepsApp(t *testing.T) {
	e := newEnv(t)
	e.s.cfg.SMS = sms.Unavailable{}
	ctx := context.Background()
	in := e.input(t, "phoneuser1", "phone1@red-xai.test")
	in.TwoFactor, in.Phone, in.AcceptNo2FARisk = TwoFAPhone, "+15555550123", false
	if _, err := e.s.Signup(ctx, in); code(err) != "sms_unavailable" || AsError(err).Status != 503 {
		t.Fatalf("phone signup: want sms_unavailable 503, got %v", err)
	}
	in2 := e.input(t, "phoneuser1", "phone1@red-xai.test")
	in2.TwoFactor, in2.AcceptNo2FARisk = TwoFAApp, false
	res, err := e.s.Signup(ctx, in2)
	if err != nil {
		t.Fatalf("app signup after refused phone signup (same name/email must be free): %v", err)
	}
	if res.TOTP == nil || res.TOTP.Secret == "" {
		t.Fatal("app signup: no TOTP setup")
	}
	if err := (sms.Unavailable{}).Send(ctx, "+15555550123", "x"); err != sms.ErrUnavailable {
		t.Fatalf("Unavailable.Send = %v", err)
	}
}
