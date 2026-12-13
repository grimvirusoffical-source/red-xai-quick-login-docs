package racore

import (
	"context"
	"testing"
)

func TestDemoWorldBuilds(t *testing.T) {
	w, err := NewDemo(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	ctx := context.Background()
	apps, err := w.Svc.SearchCatalog(ctx, nil, "", "", 50)
	if err != nil || len(apps) != 4 {
		t.Fatalf("%d apps, %v (an anonymous visitor sees the four all-ages apps; Rot Pit is in review, Grim Arena is 13+ and Night Rot is 18+)", len(apps), err)
	}
	// the owner can sign in with the code the demo hands out
	res, err := w.Svc.Login(ctx, LoginInput{Email: w.Emails.Owner, Password: w.Password, IP: "198.51.100.7"})
	if err != nil || res.Step != StepTOTP {
		t.Fatalf("%v %+v", err, res)
	}
	sess, _, _ := w.Svc.SessionFromToken(ctx, res.Token)
	if err := w.Svc.CompleteTOTP(ctx, sess, w.Code(w.Emails.Owner)); err != nil {
		t.Fatal(err)
	}
	if w.Secret(w.Emails.Owner) == "" {
		t.Fatal("no secret")
	}
	adm, _ := w.Svc.Account(ctx, 2)
	q, err := w.Svc.ReviewQueue(ctx, adm)
	if err != nil || len(q) != 1 {
		t.Fatalf("review queue %d %v", len(q), err)
	}
	certs, _ := w.Svc.CertQueue(ctx, adm, false)
	if len(certs) != 1 || certs[0].State != CertReady {
		t.Fatalf("%+v", certs)
	}
	if v, _ := w.Svc.VerifyLedger(ctx); v == nil {
		t.Fatal("ledger")
	}
}
