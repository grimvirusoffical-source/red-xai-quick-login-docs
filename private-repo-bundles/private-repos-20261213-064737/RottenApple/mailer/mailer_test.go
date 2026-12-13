package mailer

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"math/big"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const testPW = "s3cret-app-password"

type fakeSMTP struct {
	ln       net.Listener
	cert     tls.Certificate
	pool     *x509.CertPool
	implicit bool
	noTLS    bool
	reject   string // RCPT address answered 550
	mu       sync.Mutex
	data     []string
	authOK   int
	authBad  int
}

func newFake(t *testing.T, implicit, noTLS bool) *fakeSMTP {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "127.0.0.1"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(c)
	f := &fakeSMTP{cert: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool: pool, implicit: implicit, noTLS: noTLS}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if implicit {
		ln = tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{f.cert}})
	}
	f.ln = ln
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return f
}

func (f *fakeSMTP) got() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.data...)
}

func (f *fakeSMTP) port() int { return f.ln.Addr().(*net.TCPAddr).Port }

func (f *fakeSMTP) serve(c net.Conn) {
	defer c.Close()
	secure := f.implicit
	r := bufio.NewReader(c)
	w := func(s string) { c.Write([]byte(s + "\r\n")) }
	w("220 fake ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		cmd := strings.ToUpper(strings.SplitN(line, " ", 2)[0])
		switch cmd {
		case "EHLO", "HELO":
			if !secure && !f.noTLS {
				w("250-fake")
				w("250 STARTTLS")
			} else if secure {
				w("250-fake")
				w("250 AUTH PLAIN")
			} else {
				w("250-fake")
				w("250 AUTH PLAIN")
			}
		case "STARTTLS":
			w("220 go")
			tc := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{f.cert}})
			if tc.Handshake() != nil {
				return
			}
			c, r, secure = tc, bufio.NewReader(tc), true
			w = func(s string) { c.Write([]byte(s + "\r\n")) }
		case "AUTH":
			parts := strings.Fields(line)
			raw, _ := base64.StdEncoding.DecodeString(parts[len(parts)-1])
			p := strings.Split(string(raw), "\x00")
			f.mu.Lock()
			if len(p) == 3 && p[1] == "support@infected-nation.com" && p[2] == testPW {
				f.authOK++
				f.mu.Unlock()
				w("235 ok")
			} else {
				f.authBad++
				f.mu.Unlock()
				w("535 5.7.8 Username and Password not accepted")
			}
		case "MAIL":
			w("250 ok")
		case "RCPT":
			f.mu.Lock()
			rej := f.reject
			f.mu.Unlock()
			if rej != "" && strings.Contains(line, rej) {
				w("550 5.1.1 no such user")
			} else {
				w("250 ok")
			}
		case "DATA":
			w("354 go")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			f.mu.Lock()
			f.data = append(f.data, b.String())
			f.mu.Unlock()
			w("250 queued")
		case "QUIT":
			w("221 bye")
			return
		default:
			w("502 no")
		}
	}
}

func newMailer(t *testing.T, f *fakeSMTP, sec string) (*Mailer, *MemLog) {
	t.Helper()
	m, err := New(Config{Host: "127.0.0.1", Port: f.port(), Security: sec, Username: "support@infected-nation.com",
		From: "support@infected-nation.com", FromName: "Infected Nation Support", PasswordEnv: "MAILER_TEST_PW"})
	if err != nil {
		t.Fatal(err)
	}
	m.SetTLSConfig(&tls.Config{RootCAs: f.pool})
	log := &MemLog{}
	m.Log = log
	return m, log
}

func TestSendOverSTARTTLSAndImplicitTLS(t *testing.T) {
	t.Setenv("MAILER_TEST_PW", testPW)
	for _, sec := range []string{"starttls", "tls"} {
		f := newFake(t, sec == "tls", false)
		m, log := newMailer(t, f, sec)
		msg, err := DefaultTemplates().Render("password_reset", "person@example.com", map[string]interface{}{
			"Product": "Rotten Apple", "Code": "123456", "MinutesValid": 15, "Support": "support@infected-nation.com"})
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Send(context.Background(), msg); err != nil {
			t.Fatalf("%s: %v", sec, err)
		}
		if d := f.got(); len(d) != 1 || !strings.Contains(d[0], "123456") || !strings.Contains(d[0], "Subject: Reset your Rotten Apple password") {
			t.Fatalf("%s: %q", sec, d)
		}
		ev := log.Events()
		if len(ev) != 1 || ev[0].Status != "sent" || ev[0].To != "p*****@example.com" || ev[0].Template != "password_reset" {
			t.Fatalf("%+v", ev)
		}
	}
}

func TestRefusesPlaintextAndUnknownCerts(t *testing.T) {
	t.Setenv("MAILER_TEST_PW", testPW)
	f := newFake(t, false, true) // no STARTTLS offered
	m, _ := newMailer(t, f, "starttls")
	err := m.Send(context.Background(), Message{To: "a@example.com", Subject: "x", Body: "y"})
	if !errors.Is(err, ErrNoTLS) && !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("plaintext: %v", err)
	}
	f.mu.Lock()
	n := f.authOK + f.authBad
	f.mu.Unlock()
	if n != 0 {
		t.Fatal("credentials sent without TLS")
	}
	f2 := newFake(t, false, false)
	m2, _ := New(Config{Host: "127.0.0.1", Port: f2.port(), From: "support@infected-nation.com", PasswordEnv: "MAILER_TEST_PW"})
	if err := m2.Send(context.Background(), Message{To: "a@example.com", Subject: "x", Body: "y"}); err == nil {
		t.Fatal("untrusted certificate accepted")
	}
	if _, err := New(Config{Host: "h", From: "a@b.c", Security: "none"}); err == nil {
		t.Fatal("plaintext mode accepted")
	}
}

func TestPasswordNeverLeaksAndBouncesAreLogged(t *testing.T) {
	f := newFake(t, false, false)
	m, log := newMailer(t, f, "starttls")
	t.Setenv("MAILER_TEST_PW", "")
	if err := m.Send(context.Background(), Message{To: "a@example.com", Subject: "x", Body: "y"}); !errors.Is(err, ErrNoPassword) {
		t.Fatalf("no password: %v", err)
	}
	t.Setenv("MAILER_TEST_PW", "wrong-password-value")
	err := m.Send(context.Background(), Message{To: "b@example.com", Subject: "x", Body: "y"})
	if err == nil || strings.Contains(err.Error(), "wrong-password-value") {
		t.Fatalf("bad password: %v", err)
	}
	t.Setenv("MAILER_TEST_PW", testPW)
	f.mu.Lock()
	f.reject = "gone@example.com"
	f.mu.Unlock()
	err = m.Send(context.Background(), Message{To: "gone@example.com", Subject: "x", Body: "y"})
	var b *Bounce
	if !errors.As(err, &b) || b.Code != 550 {
		t.Fatalf("bounce: %v", err)
	}
	for _, e := range log.Events() {
		if strings.Contains(e.Error, "wrong-password-value") || strings.Contains(e.Error, testPW) {
			t.Fatalf("password in log: %+v", e)
		}
	}
	ev := log.Events()
	if ev[len(ev)-1].Status != "bounced" || ev[len(ev)-1].Code != 550 {
		t.Fatalf("%+v", ev)
	}
}

func TestHeaderInjectionAndRateLimits(t *testing.T) {
	t.Setenv("MAILER_TEST_PW", testPW)
	f := newFake(t, false, false)
	m, log := newMailer(t, f, "starttls")
	for _, bad := range []Message{
		{To: "a@example.com\r\nBcc: x@evil.test", Subject: "x"},
		{To: "a@example.com", Subject: "x\r\nBcc: x@evil.test"},
		{To: "a@example.com, b@example.com", Subject: "x"},
		{To: "Name <a@example.com>", Subject: "x"},
	} {
		if err := m.Send(context.Background(), bad); !errors.Is(err, ErrBadMessage) {
			t.Fatalf("%q: %v", bad.To, err)
		}
	}
	now := time.Unix(1_800_000_000, 0)
	m.Now = func() time.Time { return now }
	for i := 0; i < 5; i++ {
		if err := m.Send(context.Background(), Message{To: "same@example.com", Subject: "s" + strconv.Itoa(i), Body: "b"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Send(context.Background(), Message{To: "same@example.com", Subject: "s", Body: "b"}); err != ErrRateLimited {
		t.Fatalf("per recipient: %v", err)
	}
	now = now.Add(61 * time.Minute)
	if err := m.Send(context.Background(), Message{To: "same@example.com", Subject: "s", Body: "b"}); err != nil {
		t.Fatalf("after an hour: %v", err)
	}
	if ev := log.Events(); ev[len(ev)-2].Status != "rate_limited" {
		t.Fatalf("%+v", ev)
	}
	// non-ASCII subjects are encoded, bodies are quoted-printable
	raw, err := m.Build(Message{To: "a@example.com", Subject: "Café ✓", Body: "naïve " + strings.Repeat("x", 100)})
	if err != nil || !strings.Contains(string(raw), "=?utf-8?q?") || !strings.Contains(string(raw), "=\r\n") {
		t.Fatalf("%v %s", err, raw)
	}
}

func TestTemplates(t *testing.T) {
	tp := DefaultTemplates()
	if _, err := tp.Render("twofa_setup_link", "a@example.com", map[string]interface{}{"Product": "Rotten Apple"}); err == nil {
		t.Fatal("missing field accepted")
	}
	for _, n := range []string{"password_reset", "email_verify", "twofa_setup_link", "moderation_notice", "appeal_update", "test"} {
		if _, ok := tp.subj[n]; !ok {
			t.Fatal(n)
		}
	}
	if Mask("support@infected-nation.com") != "s******@infected-nation.com" {
		t.Fatal(Mask("support@infected-nation.com"))
	}
}
