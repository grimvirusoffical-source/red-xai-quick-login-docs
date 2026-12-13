package mail

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"
)

func envOf(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestConfigFromEnvDefaultsToGmail(t *testing.T) {
	cfg, err := ConfigFromEnv(envOf(nil), "Red-XAI Accounts")
	if err != nil {
		t.Fatal(err)
	}
	want := DefaultInfectedNation()
	want.FromName = "Red-XAI Accounts"
	if cfg != want {
		t.Fatalf("unset env must keep the Gmail default\n got %+v\nwant %+v", cfg, want)
	}
	m, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	c := m.Config()
	if c.Host != "smtp.gmail.com" || c.Port != 587 || c.Security != "starttls" || c.Username != "support@infected-nation.com" || c.PasswordEnv != "SUPPORT_EMAIL_PASSWORD" || c.ReplyTo != "" {
		t.Fatalf("default changed: %+v", c)
	}
}

func cloudflareEnv() map[string]string {
	return map[string]string{
		"MAIL_HOST": "smtp.mx.cloudflare.net", "MAIL_PORT": "465", "MAIL_SECURITY": "tls", "MAIL_USER": "api_token",
		"MAIL_PASSWORD_ENV": "CF_EMAIL_SENDING_TOKEN", "MAIL_FROM": "InfectedSupport@red-xai.com",
		"MAIL_REPLY_TO": "support@infected-nation.com",
	}
}

func TestConfigFromEnvCloudflare(t *testing.T) {
	cfg, err := ConfigFromEnv(envOf(cloudflareEnv()), "Red-XAI Accounts")
	if err != nil {
		t.Fatal(err)
	}
	m, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	c := m.Config()
	if c.Host != "smtp.mx.cloudflare.net" || c.Port != 465 || c.Security != "tls" || c.Username != "api_token" ||
		c.PasswordEnv != "CF_EMAIL_SENDING_TOKEN" || c.From != "InfectedSupport@red-xai.com" || c.ReplyTo != "support@infected-nation.com" || c.FromName != "Red-XAI Accounts" {
		t.Fatalf("cloudflare config wrong: %+v", c)
	}
}

func TestConfigFromEnvHostAlonePicksDefaults(t *testing.T) {
	cfg, err := ConfigFromEnv(envOf(map[string]string{"MAIL_HOST": "smtp.example.com", "MAIL_FROM": "a@example.com"}), "")
	if err != nil {
		t.Fatal(err)
	}
	m, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	c := m.Config()
	if c.Port != 587 || c.Security != "starttls" || c.Username != "a@example.com" {
		t.Fatalf("got %+v", c)
	}
	cfg, _ = ConfigFromEnv(envOf(map[string]string{"MAIL_HOST": "smtp.example.com", "MAIL_PORT": "465"}), "")
	if cfg.Security != "tls" {
		t.Fatalf("port 465 without MAIL_SECURITY should mean implicit TLS, got %q", cfg.Security)
	}
}

func TestConfigFromEnvRejectsBadValues(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"port":   {"MAIL_PORT": "abc"},
		"port0":  {"MAIL_PORT": "0"},
		"pwenv":  {"MAIL_PASSWORD_ENV": "X=1"},
		"plain":  {"MAIL_SECURITY": "none"},
		"reply":  {"MAIL_REPLY_TO": "a@b.com, c@d.com"},
		"from":   {"MAIL_FROM": "Bob <bob@x.com>"},
		"user":   {"MAIL_USER": "a\r\nRCPT TO:<x@y>"},
		"replyn": {"MAIL_REPLY_TO": "a@b.com\r\nBcc: x@y.com"},
	} {
		cfg, err := ConfigFromEnv(envOf(env), "")
		if err == nil {
			_, err = New(cfg)
		}
		if err == nil {
			t.Errorf("%s: accepted %v", name, env)
		}
	}
}

func TestBuildReplyToHeader(t *testing.T) {
	cfg, _ := ConfigFromEnv(envOf(cloudflareEnv()), "Red-XAI Accounts")
	m, _ := New(cfg)
	raw, err := m.Build(Message{To: "x@example.com", Subject: "Verify", Body: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if !strings.Contains(s, "\r\nReply-To: support@infected-nation.com\r\n") || !strings.Contains(s, "From: \"Red-XAI Accounts\" <InfectedSupport@red-xai.com>\r\n") {
		t.Fatalf("headers wrong:\n%s", s)
	}
	if !strings.Contains(s, "@red-xai.com>\r\n") {
		t.Fatalf("Message-ID should use the From domain:\n%s", s)
	}
	def, _ := New(DefaultInfectedNation())
	raw, _ = def.Build(Message{To: "x@example.com", Subject: "Verify", Body: "hi"})
	if strings.Contains(string(raw), "Reply-To") {
		t.Fatal("no Reply-To header expected without MAIL_REPLY_TO")
	}
}

// fakeSMTPS is a minimal implicit-TLS SMTP server that records AUTH PLAIN credentials and the message.
type fakeSMTPS struct {
	ln       net.Listener
	user, pw string
	from     string
	data     string
	done     chan struct{}
}

func selfSigned(t *testing.T, host string) tls.Certificate {
	k, _ := rsa.GenerateKey(rand.Reader, 2048)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: host}, DNSNames: []string{host},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k}
}

func startFakeSMTPS(t *testing.T, cert tls.Certificate) *fakeSMTPS {
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSMTPS{ln: ln, done: make(chan struct{})}
	go func() {
		defer close(f.done)
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		w := func(s string) { c.Write([]byte(s + "\r\n")) }
		w("220 fake ESMTP")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			up := strings.ToUpper(line)
			switch {
			case strings.HasPrefix(up, "EHLO"):
				w("250-fake")
				w("250 AUTH PLAIN")
			case strings.HasPrefix(up, "AUTH PLAIN "):
				b, _ := base64.StdEncoding.DecodeString(line[len("AUTH PLAIN "):])
				p := strings.Split(string(b), "\x00")
				if len(p) == 3 {
					f.user, f.pw = p[1], p[2]
				}
				w("235 ok")
			case strings.HasPrefix(up, "MAIL FROM:"):
				f.from = line[len("MAIL FROM:"):]
				w("250 ok")
			case strings.HasPrefix(up, "RCPT TO:"):
				w("250 ok")
			case up == "DATA":
				w("354 go")
				var b strings.Builder
				for {
					l, err := r.ReadString('\n')
					if err != nil || l == ".\r\n" {
						break
					}
					b.WriteString(l)
				}
				f.data = b.String()
				w("250 queued")
			case up == "QUIT":
				w("221 bye")
				return
			default:
				w("250 ok")
			}
		}
	}()
	return f
}

func TestSendImplicitTLSWithAPITokenUser(t *testing.T) {
	const host = "smtp.mx.cloudflare.net"
	cert := selfSigned(t, host)
	srv := startFakeSMTPS(t, cert)
	defer srv.ln.Close()
	t.Setenv("CF_EMAIL_SENDING_TOKEN", "test-token-value")
	cfg, _ := ConfigFromEnv(envOf(cloudflareEnv()), "Red-XAI Accounts")
	m, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	leaf, _ := x509.ParseCertificate(cert.Certificate[0])
	pool.AddCert(leaf)
	m.SetTLSConfig(&tls.Config{RootCAs: pool})
	addr := srv.ln.Addr().String()
	m.dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}
	if err := m.Send(context.Background(), Message{To: "support@infected-nation.com", Subject: "Test", Body: "hello"}); err != nil {
		t.Fatal(err)
	}
	<-srv.done
	if srv.user != "api_token" || srv.pw != "test-token-value" {
		t.Fatalf("auth user=%q pwlen=%d", srv.user, len(srv.pw))
	}
	if !strings.Contains(srv.from, "InfectedSupport@red-xai.com") || !strings.Contains(srv.data, "Reply-To: support@infected-nation.com") {
		t.Fatalf("from=%q data=%q", srv.from, srv.data)
	}
}
