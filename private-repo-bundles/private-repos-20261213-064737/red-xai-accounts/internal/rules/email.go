package rules

import (
	"context"
	_ "embed"
	"errors"
	"net"
	"net/mail"
	"strings"
)

//go:embed disposable.txt
var disposableList string

var disposable = func() map[string]bool {
	m := map[string]bool{}
	for _, l := range strings.Split(disposableList, "\n") {
		l = strings.TrimSpace(strings.ToLower(l))
		if l != "" && !strings.HasPrefix(l, "#") {
			m[l] = true
		}
	}
	return m
}()

// IsDisposable reports whether domain (or a parent domain) is on the disposable-mail list.
func IsDisposable(domain string) bool {
	d := strings.ToLower(strings.TrimSuffix(domain, "."))
	for {
		if disposable[d] {
			return true
		}
		i := strings.IndexByte(d, '.')
		if i < 0 {
			return false
		}
		d = d[i+1:]
		if !strings.Contains(d, ".") {
			return false
		}
	}
}

// IsReservedExample reports whether domain is (or is under) one of the RFC 2606 reserved example domains
// example.com, example.net, example.org. Production refuses them; dev and tests allow them.
func IsReservedExample(domain string) bool {
	d := strings.ToLower(strings.TrimSuffix(domain, "."))
	for _, r := range []string{"example.com", "example.net", "example.org"} {
		if d == r || strings.HasSuffix(d, "."+r) {
			return true
		}
	}
	return false
}

// ReservedExampleError is returned for example.com/.net/.org in production.
func ReservedExampleError() *Error {
	return fail("email", "email_disposable", "Example domains (example.com, example.net, example.org) cannot receive mail. Use your own email address.")
}

// FoldEmail is the lower-cased address.
func FoldEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// CanonicalEmail is the uniqueness key: the folded address, with Gmail variants collapsed (dots and +tags in
// the local part ignored, googlemail.com = gmail.com). The stored address stays as typed.
func CanonicalEmail(s string) string {
	f := FoldEmail(s)
	at := strings.LastIndexByte(f, '@')
	if at < 1 {
		return f
	}
	local, dom := f[:at], f[at+1:]
	if dom == "googlemail.com" {
		dom = "gmail.com"
	}
	if dom == "gmail.com" {
		if i := strings.IndexByte(local, '+'); i >= 0 {
			local = local[:i]
		}
		local = strings.ReplaceAll(local, ".", "")
	}
	return local + "@" + dom
}

// EmailSyntax checks the address shape: one plain addr-spec, ASCII, a dotted domain, at most 254 chars.
func EmailSyntax(s string) (domain string, e *Error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", fail("email", "email_required", "Enter your email address.")
	}
	bad := fail("email", "email_syntax", "That is not a valid email address.")
	if len(s) > EmailMax || strings.ContainsAny(s, " \t\r\n<>,;\"'\\()[]") {
		return "", bad
	}
	for _, r := range s {
		if r > 126 || r < 33 {
			return "", bad
		}
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s || a.Name != "" {
		return "", bad
	}
	at := strings.LastIndexByte(s, '@')
	local, dom := s[:at], s[at+1:]
	if len(local) == 0 || len(local) > 64 || strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") || strings.Contains(local, "..") {
		return "", bad
	}
	labels := strings.Split(dom, ".")
	if len(labels) < 2 {
		return "", bad
	}
	for _, l := range labels {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return "", bad
		}
		for _, r := range l {
			if !(isASCIILetter(r) || isDigit(r) || r == '-') {
				return "", bad
			}
		}
	}
	if tld := labels[len(labels)-1]; len(tld) < 2 || isDigit(rune(tld[0])) {
		return "", bad
	}
	return strings.ToLower(dom), nil
}

// Resolver is the DNS view the email check needs (net.Resolver satisfies it).
type Resolver interface {
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
	LookupHost(ctx context.Context, host string) ([]string, error)
}

// DomainAcceptsMail reports whether the domain has MX records, or failing that A/AAAA records (RFC 5321
// implicit MX). It only asks DNS: no connection is made to any mail server.
func DomainAcceptsMail(ctx context.Context, r Resolver, domain string) bool {
	ok, _ := DomainMail(ctx, r, domain)
	return ok
}

// DomainMail is DomainAcceptsMail plus whether the answer is certain: unsure is true when DNS itself failed
// (timeout, SERVFAIL) rather than saying the name or records do not exist.
func DomainMail(ctx context.Context, r Resolver, domain string) (ok, unsure bool) {
	mx, err := r.LookupMX(ctx, domain)
	if err == nil {
		for _, m := range mx {
			if m.Host != "." && m.Host != "" { // "." is a null MX (RFC 7505): the domain takes no mail
				return true, false
			}
		}
		if len(mx) > 0 {
			return false, false
		}
	} else if temporary(err) {
		unsure = true
	}
	addrs, err2 := r.LookupHost(ctx, domain)
	if err2 == nil && len(addrs) > 0 {
		return true, false
	}
	return false, unsure || (err2 != nil && temporary(err2))
}

func temporary(err error) bool {
	var de *net.DNSError
	if errors.As(err, &de) {
		return !de.IsNotFound && (de.IsTimeout || de.IsTemporary || !de.IsNotFound)
	}
	return false
}

// EmailPolicy tunes ValidateEmailWith.
type EmailPolicy struct {
	// BlockReservedExamples refuses the RFC 2606 example domains (production mode).
	BlockReservedExamples bool
}

// ValidateEmail runs syntax, disposable and DNS checks (not uniqueness) with the dev/test policy.
func ValidateEmail(ctx context.Context, r Resolver, s string) *Error {
	return ValidateEmailWith(ctx, r, s, EmailPolicy{})
}

// ValidateEmailWith is ValidateEmail with an explicit policy.
func ValidateEmailWith(ctx context.Context, r Resolver, s string, p EmailPolicy) *Error {
	dom, e := EmailSyntax(s)
	if e != nil {
		return e
	}
	if p.BlockReservedExamples && IsReservedExample(dom) {
		return ReservedExampleError()
	}
	if IsDisposable(dom) {
		return fail("email", "email_disposable", "Disposable email addresses cannot be used. Use your own email or a business address.")
	}
	if r != nil {
		if ok, unsure := DomainMail(ctx, r, dom); !ok {
			if unsure {
				e := fail("email", "email_unverifiable", "We could not check that email domain right now. Try again in a moment.")
				e.Status = 503
				return e
			}
			return fail("email", "email_domain", "That email domain does not accept mail. Check for typos.")
		}
	}
	return nil
}
