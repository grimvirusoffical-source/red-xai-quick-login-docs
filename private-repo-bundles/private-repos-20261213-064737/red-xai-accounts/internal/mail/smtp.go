// Copied from Rotten Apple's mailer package (same owner, Red-XAI LLC) so this module builds on its own.

// Package mailer is a small, dependency-free SMTP email sender shared by Rotten Apple and reusable by RedX,
// Gendragoon and QuickLaunch: password resets, email verification, 2FA setup links, moderation and appeal
// notices.
//
// Rules it enforces:
//   - TLS is required. Security "starttls" (port 587) refuses a server that does not offer STARTTLS;
//     "tls" (port 465) is implicit TLS. Certificates are verified against Host; TLS 1.2 minimum. There is
//     no plaintext mode.
//   - The password is never a config field and is never logged: it is read from an environment variable
//     (default SUPPORT_EMAIL_PASSWORD) at send time, and any error text is scrubbed of it.
//   - Header injection is refused (CR/LF in addresses or subject), addresses are parsed strictly.
//   - Rate limits: per recipient and global, so a bug or an attacker cannot turn it into a spam cannon.
//   - Every attempt is written to an EventLog (sent, bounced = permanent 5xx from the server, error,
//     rate_limited) with the recipient masked. Asynchronous bounces (DSN mails arriving later in the
//     mailbox) are NOT read; see docs/EMAIL.md.
//
// infected-nation.com mail is Google Workspace (MX aspmx.l.google.com, SPF include:_spf.google.com), so
// the submission server is smtp.gmail.com:587 (STARTTLS) or :465 (TLS), with the mailbox address as the
// user and a Google app password (DefaultInfectedNation).
package mail

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultPasswordEnv is where the SMTP password is read from.
const DefaultPasswordEnv = "SUPPORT_EMAIL_PASSWORD"

// Config describes the submission server. There is deliberately no Password field.
type Config struct {
	Host     string // e.g. smtp.gmail.com
	Port     int    // 587 (starttls) or 465 (tls)
	Security string // "starttls" | "tls"
	Username string // usually the From address
	From     string // envelope and header sender, e.g. support@infected-nation.com
	FromName string // display name, e.g. "Rotten Apple Support"
	ReplyTo  string // optional Reply-To address, e.g. support@infected-nation.com
	// PasswordEnv names the environment variable holding the password (default SUPPORT_EMAIL_PASSWORD).
	PasswordEnv string
	HelloName   string        // EHLO name (default "localhost")
	Timeout     time.Duration // whole-conversation deadline (default 30s)
	// Limits (defaults: 5 per recipient per hour, 60 per minute overall). Negative = no limit (tests only).
	PerRecipientPerHour int
	PerMinute           int
}

// DefaultInfectedNation is the config for support@infected-nation.com on Google Workspace.
func DefaultInfectedNation() Config {
	return Config{Host: "smtp.gmail.com", Port: 587, Security: "starttls", Username: "support@infected-nation.com",
		From: "support@infected-nation.com", FromName: "Red-XAI Accounts"}
}

// Message is one plain-text message to one recipient.
type Message struct {
	To       string
	Subject  string
	Body     string
	Template string // template name, for the event log only
}

// Event is one line of the bounce/error log. The recipient is masked; no body, no password.
type Event struct {
	AtMs     int64  `json:"atMs"`
	To       string `json:"to"`     // masked, e.g. s***@infected-nation.com
	ToHash   string `json:"toHash"` // sha256 of the folded address, to correlate without storing it
	Template string `json:"template,omitempty"`
	Status   string `json:"status"` // sent | bounced | error | rate_limited | refused
	Code     int    `json:"code,omitempty"`
	Error    string `json:"error,omitempty"`
}

// EventLog receives events. Implementations must not block for long.
type EventLog interface{ Record(Event) }

// Errors.
var (
	ErrRateLimited = errors.New("mailer: rate limit reached, message not sent")
	ErrNoPassword  = errors.New("mailer: the SMTP password environment variable is not set")
	ErrBadMessage  = errors.New("mailer: refused message")
	ErrNoTLS       = errors.New("mailer: the server does not offer STARTTLS; refusing to send without TLS")
)

// Bounce is a permanent (5xx) rejection by the server.
type Bounce struct {
	Code int
	Msg  string
}

func (b *Bounce) Error() string {
	return fmt.Sprintf("mailer: rejected by the server (%d): %s", b.Code, b.Msg)
}

// Mailer sends through one SMTP server.
type Mailer struct {
	cfg  Config
	Log  EventLog
	Now  func() time.Time
	dial func(ctx context.Context, network, addr string) (net.Conn, error)
	tls  *tls.Config

	mu     sync.Mutex
	perTo  map[string][]time.Time
	global []time.Time
}

// New validates the config. It does not read the password (that happens per send).
func New(cfg Config) (*Mailer, error) {
	if cfg.Host == "" || strings.ContainsAny(cfg.Host, " \r\n/") {
		return nil, errors.New("mailer: host is required")
	}
	switch cfg.Security {
	case "", "starttls":
		cfg.Security = "starttls"
		if cfg.Port == 0 {
			cfg.Port = 587
		}
	case "tls":
		if cfg.Port == 0 {
			cfg.Port = 465
		}
	default:
		return nil, fmt.Errorf("mailer: security must be starttls or tls (there is no plaintext mode), got %q", cfg.Security)
	}
	if _, err := mail.ParseAddress(cfg.From); err != nil || strings.ContainsAny(cfg.From, "\r\n<>") {
		return nil, errors.New("mailer: from must be a plain address")
	}
	if cfg.ReplyTo != "" {
		if a, err := mail.ParseAddress(cfg.ReplyTo); err != nil || a.Address != cfg.ReplyTo || strings.ContainsAny(cfg.ReplyTo, "\r\n<>,;") {
			return nil, errors.New("mailer: reply-to must be a plain address")
		}
	}
	if strings.ContainsAny(cfg.Username, "\r\n") {
		return nil, errors.New("mailer: bad username")
	}
	if strings.ContainsAny(cfg.FromName, "\r\n") {
		return nil, errors.New("mailer: bad from name")
	}
	if cfg.Username == "" {
		cfg.Username = cfg.From
	}
	if cfg.PasswordEnv == "" {
		cfg.PasswordEnv = DefaultPasswordEnv
	}
	if cfg.HelloName == "" {
		cfg.HelloName = "localhost"
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 30 * time.Second
	}
	if cfg.PerRecipientPerHour == 0 {
		cfg.PerRecipientPerHour = 5
	}
	if cfg.PerMinute == 0 {
		cfg.PerMinute = 60
	}
	m := &Mailer{cfg: cfg, perTo: map[string][]time.Time{}}
	m.tls = &tls.Config{ServerName: cfg.Host, MinVersion: tls.VersionTLS12}
	var d net.Dialer
	m.dial = d.DialContext
	return m, nil
}

// SetTLSConfig replaces the TLS settings (tests with a local server). ServerName and MinVersion are kept.
func (m *Mailer) SetTLSConfig(c *tls.Config) {
	c = c.Clone()
	c.ServerName = m.cfg.Host
	if c.MinVersion < tls.VersionTLS12 {
		c.MinVersion = tls.VersionTLS12
	}
	m.tls = c
}

// Config returns the config (it holds no secret).
func (m *Mailer) Config() Config { return m.cfg }

func (m *Mailer) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// Mask hides most of the local part: support@x.com -> s******@x.com.
func Mask(addr string) string {
	at := strings.LastIndexByte(addr, '@')
	if at <= 0 {
		return "***"
	}
	return addr[:1] + strings.Repeat("*", at-1) + addr[at:]
}

func hashAddr(a string) string {
	h := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(a))))
	return hex.EncodeToString(h[:8])
}

func (m *Mailer) record(msg Message, status string, code int, err error) {
	if m.Log == nil {
		return
	}
	e := Event{AtMs: m.now().UnixMilli(), To: Mask(msg.To), ToHash: hashAddr(msg.To), Template: msg.Template, Status: status, Code: code}
	if err != nil {
		e.Error = m.scrub(err.Error())
	}
	m.Log.Record(e)
}

// scrub removes the password from any text that might be logged or returned.
func (m *Mailer) scrub(s string) string {
	if pw := os.Getenv(m.cfg.PasswordEnv); len(pw) >= 4 {
		s = strings.ReplaceAll(s, pw, "[redacted]")
	}
	return s
}

func (m *Mailer) allow(to string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	keep := func(l []time.Time, win time.Duration) []time.Time {
		out := l[:0]
		for _, t := range l {
			if now.Sub(t) < win {
				out = append(out, t)
			}
		}
		return out
	}
	key := strings.ToLower(to)
	m.perTo[key] = keep(m.perTo[key], time.Hour)
	m.global = keep(m.global, time.Minute)
	if m.cfg.PerRecipientPerHour > 0 && len(m.perTo[key]) >= m.cfg.PerRecipientPerHour {
		return false
	}
	if m.cfg.PerMinute > 0 && len(m.global) >= m.cfg.PerMinute {
		return false
	}
	m.perTo[key] = append(m.perTo[key], now)
	m.global = append(m.global, now)
	return true
}

// Build renders the RFC 5322 message (exported for tests and previews).
func (m *Mailer) Build(msg Message) ([]byte, error) {
	if strings.ContainsAny(msg.To, "\r\n<>,;") || strings.ContainsAny(msg.Subject, "\r\n") {
		return nil, ErrBadMessage
	}
	to, err := mail.ParseAddress(msg.To)
	if err != nil || to.Address != strings.TrimSpace(msg.To) {
		return nil, fmt.Errorf("%w: not a single plain address", ErrBadMessage)
	}
	if len(msg.Body) > 256<<10 || len(msg.Subject) > 300 {
		return nil, fmt.Errorf("%w: too long", ErrBadMessage)
	}
	var b strings.Builder
	from := (&mail.Address{Name: m.cfg.FromName, Address: m.cfg.From}).String()
	id := make([]byte, 12)
	_, _ = rand.Read(id)
	domain := m.cfg.From[strings.LastIndexByte(m.cfg.From, '@')+1:]
	hdr := [][2]string{
		{"From", from},
		{"To", to.Address},
		{"Subject", mime.QEncoding.Encode("utf-8", msg.Subject)},
		{"Reply-To", m.cfg.ReplyTo},
		{"Date", m.now().UTC().Format(time.RFC1123Z)},
		{"Message-ID", "<" + hex.EncodeToString(id) + "@" + domain + ">"},
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "quoted-printable"},
		{"Auto-Submitted", "auto-generated"},
	}
	for _, h := range hdr {
		if h[1] == "" {
			continue
		}
		b.WriteString(h[0] + ": " + h[1] + "\r\n")
	}
	b.WriteString("\r\n")
	qp := quotedprintable.NewWriter(&b)
	body := strings.ReplaceAll(strings.ReplaceAll(msg.Body, "\r\n", "\n"), "\n", "\r\n")
	if _, err := qp.Write([]byte(body)); err != nil {
		return nil, err
	}
	if err := qp.Close(); err != nil {
		return nil, err
	}
	return []byte(b.String()), nil
}

// Send delivers one message. It returns ErrRateLimited, ErrNoPassword, *Bounce (permanent rejection) or a
// transport error; errors never contain the password.
func (m *Mailer) Send(ctx context.Context, msg Message) error {
	raw, err := m.Build(msg)
	if err != nil {
		m.record(msg, "refused", 0, err)
		return err
	}
	if !m.allow(msg.To) {
		m.record(msg, "rate_limited", 0, nil)
		return ErrRateLimited
	}
	pw := os.Getenv(m.cfg.PasswordEnv)
	if pw == "" {
		m.record(msg, "error", 0, ErrNoPassword)
		return ErrNoPassword
	}
	err = m.deliver(ctx, msg.To, raw, pw)
	if err == nil {
		m.record(msg, "sent", 250, nil)
		return nil
	}
	var b *Bounce
	if errors.As(err, &b) {
		m.record(msg, "bounced", b.Code, err)
		return err
	}
	clean := errors.New(m.scrub(err.Error()))
	m.record(msg, "error", codeOf(err), clean)
	return clean
}

func codeOf(err error) int {
	var te *textproto.Error
	if errors.As(err, &te) {
		return te.Code
	}
	return 0
}

// classify turns a permanent 5xx reply into a Bounce.
func classify(err error) error {
	var te *textproto.Error
	if errors.As(err, &te) && te.Code >= 500 && te.Code < 600 {
		return &Bounce{Code: te.Code, Msg: te.Msg}
	}
	return err
}

func (m *Mailer) deliver(ctx context.Context, to string, raw []byte, pw string) error {
	ctx, cancel := context.WithTimeout(ctx, m.cfg.Timeout)
	defer cancel()
	addr := net.JoinHostPort(m.cfg.Host, strconv.Itoa(m.cfg.Port))
	conn, err := m.dial(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if m.cfg.Security == "tls" {
		tc := tls.Client(conn, m.tls)
		if err := tc.HandshakeContext(ctx); err != nil {
			conn.Close()
			return fmt.Errorf("mailer: TLS: %w", err)
		}
		conn = tc
	}
	c, err := smtp.NewClient(conn, m.cfg.Host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if err := c.Hello(m.cfg.HelloName); err != nil {
		return err
	}
	if m.cfg.Security == "starttls" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return ErrNoTLS
		}
		if err := c.StartTLS(m.tls); err != nil {
			return fmt.Errorf("mailer: STARTTLS: %w", err)
		}
	}
	if st, ok := c.TLSConnectionState(); !ok || !st.HandshakeComplete {
		return ErrNoTLS
	}
	if ok, _ := c.Extension("AUTH"); !ok {
		return errors.New("mailer: the server offers no AUTH after TLS")
	}
	if err := c.Auth(smtp.PlainAuth("", m.cfg.Username, pw, m.cfg.Host)); err != nil {
		return fmt.Errorf("mailer: sign-in to the SMTP server failed: %v", err)
	}
	if err := c.Mail(m.cfg.From); err != nil {
		return classify(err)
	}
	if err := c.Rcpt(to); err != nil {
		return classify(err)
	}
	w, err := c.Data()
	if err != nil {
		return classify(err)
	}
	if _, err := w.Write(raw); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return classify(err)
	}
	return c.Quit()
}
