package rules

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func code(e *Error) string {
	if e == nil {
		return ""
	}
	return e.Code
}

func TestUsernameBoundaries(t *testing.T) {
	cases := map[string]string{
		"abcdefg":               "username_short", // 7
		"abcdefgh":              "",               // 8
		"ab1234567":             "username_letters",
		"abc12345":              "", // exactly 3 letters
		"a_b.c-12":              "", // 3 letters with allowed symbols
		"ab_.-123":              "username_letters",
		"abcd efgh":             "username_chars",
		"abcd@efgh":             "username_chars",
		"abcdéfgh":              "username_chars",
		strings.Repeat("a", 32): "",
		strings.Repeat("a", 33): "username_long",
		"":                      "username_short",
		"grim<script>":          "username_chars",
		"GRIM_player":           "",
		"12345678":              "username_letters",
		"ab345678":              "username_letters",
		"a1b2c3d4":              "",
		"abc'defg":              "username_chars",
		"abc/defg":              "username_chars",
		"abc\x00defg":           "username_chars",
		strings.Repeat("ab", 4): "",
	}
	for in, want := range cases {
		if got := code(ValidateUsername(in)); got != want {
			t.Errorf("ValidateUsername(%q) = %q, want %q", in, got, want)
		}
	}
	if FoldUsername("Grim_Player") != FoldUsername("grim_player") {
		t.Fatal("fold must be case-insensitive")
	}
}

func TestUsernameChecksHints(t *testing.T) {
	c := UsernameChecks("ab")
	for _, k := range c {
		if k.ID == "chars" && !k.OK {
			t.Fatal("chars should be ok for ab")
		}
		if k.ID == "length" && k.OK {
			t.Fatal("length must fail")
		}
	}
}

func pw(n int) string {
	base := "Aa1!"
	return base + strings.Repeat("x", n-len(base))
}

func TestPasswordBoundaries(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{pw(11), "password_short"},
		{pw(12), ""},
		{pw(665), ""},
		{pw(666), "password_long"},
		{"aaaaaaaaaaa1!", "password_upper"},
		{"AAAAAAAAAAA1!", "password_lower"},
		{"Aaaaaaaaaaaa!", "password_digit"},
		{"Aaaaaaaaaaaa1", "password_special"},
		{"Aaaaaaaaaa1! ", "password_chars"},
		{"Aaaaaaaaaa1!\"", "password_chars"},
		{"Aaaaaaaaaa1!'", "password_chars"},
		{"Aaaaaaaaaa1!\\", "password_chars"},
		{"Aaaaaaaaaa1!`", "password_chars"},
		{"Aaaaaaaaaa1!<", "password_chars"},
		{"Aaaaaaaaaa1!é", "password_chars"},
		{"Correct-Horse-Battery-9", ""},
	}
	for _, c := range cases {
		if got := code(ValidatePassword(c.in)); got != c.want {
			t.Errorf("ValidatePassword(len %d %q...) = %q, want %q", len(c.in), c.in[:min(len(c.in), 16)], got, c.want)
		}
	}
	for _, r := range SafeSpecials {
		if e := ValidatePassword("Aaaaaaaaaaa1" + string(r)); e != nil {
			t.Errorf("safe special %q refused: %v", r, e)
		}
	}
}

func TestPasswordChecksAllGreen(t *testing.T) {
	for _, c := range PasswordChecks("Correct-Horse-9") {
		if !c.OK {
			t.Errorf("%s not ok", c.ID)
		}
	}
}

var now = time.Date(2026, 10, 19, 12, 0, 0, 0, time.UTC)

func TestDOBFormatAndRange(t *testing.T) {
	cases := []struct {
		in   string
		min  int
		want string
		age  int
	}{
		{"", 0, "dob_required", 0},
		{"2001-07-04", 0, "dob_format", 0},
		{"7/4/2001", 0, "dob_format", 0},
		{"07-04-2001", 0, "dob_format", 0},
		{"07/04/01", 0, "dob_format", 0},
		{"ab/cd/efgh", 0, "dob_format", 0},
		{"02/30/2001", 0, "dob_invalid", 0},
		{"13/01/2001", 0, "dob_invalid", 0},
		{"10/20/2026", 0, "dob_range", 0},     // tomorrow
		{"10/19/2026", 0, "under_min_age", 0}, // age 0: valid range, refused by the central minimum
		{"10/19/1926", 0, "", 100},            // age 100 exactly
		{"10/20/1925", 0, "", 100},            // 100, birthday tomorrow
		{"10/19/1925", 0, "dob_range", 101},   // 101
		{"10/19/2013", 0, "", 13},             // 13 today
		{"10/20/2013", 0, "under_min_age", 12},
		{"10/19/2013", 5, "", 13},               // an app can't go below 13 ...
		{"10/19/2013", 16, "under_min_age", 13}, // ... but can raise it
		{"10/19/2008", 18, "", 18},
	}
	for _, c := range cases {
		_, age, e := ValidateDOB(c.in, c.min, now)
		if code(e) != c.want {
			t.Errorf("ValidateDOB(%q, min %d) = %q, want %q", c.in, c.min, code(e), c.want)
		}
		if c.want == "" && age != c.age {
			t.Errorf("ValidateDOB(%q) age %d, want %d", c.in, age, c.age)
		}
	}
	iso, _, _ := ValidateDOB("07/04/2001", 0, now)
	if iso != "2001-07-04" {
		t.Fatalf("iso %q", iso)
	}
	if AgeFromISO("2001-07-04", now) != 25 {
		t.Fatal("age from iso")
	}
	if _, _, e := ValidateDOB("10/20/2013", 0, now); e == nil || e.Status != 403 || !strings.Contains(e.Message, "13") {
		t.Fatalf("under-13 must be a clear 403: %+v", e)
	}
}

func TestEffectiveMinAge(t *testing.T) {
	for in, want := range map[int]int{0: 13, 12: 13, 13: 13, 16: 16, 18: 18} {
		if EffectiveMinAge(in) != want {
			t.Errorf("EffectiveMinAge(%d)", in)
		}
	}
	if Band(13) != "13to17" || Band(17) != "13to17" || Band(18) != "18plus" {
		t.Fatal("bands")
	}
}

func TestLeapDay(t *testing.T) {
	d, _ := ParseDOB("02/29/2008")
	if AgeOn(d, time.Date(2026, 2, 28, 0, 0, 0, 0, time.UTC)) != 17 || AgeOn(d, time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)) != 18 {
		t.Fatal("leap day age")
	}
}

type fakeDNS struct {
	mx    map[string][]*net.MX
	hosts map[string][]string
}

func (f fakeDNS) LookupMX(_ context.Context, n string) ([]*net.MX, error) {
	if v, ok := f.mx[n]; ok {
		return v, nil
	}
	return nil, errors.New("no such host")
}
func (f fakeDNS) LookupHost(_ context.Context, n string) ([]string, error) {
	if v, ok := f.hosts[n]; ok {
		return v, nil
	}
	return nil, errors.New("no such host")
}

func TestCanonicalEmail(t *testing.T) {
	for in, want := range map[string]string{
		"J.Osh+tag@Gmail.com":         "josh@gmail.com",
		"josh@googlemail.com":         "josh@gmail.com",
		"j.osh+x@infected-nation.com": "j.osh+x@infected-nation.com",
	} {
		if got := CanonicalEmail(in); got != want {
			t.Errorf("CanonicalEmail(%q) = %q", in, got)
		}
	}
}

type flakyDNS struct{}

func (flakyDNS) LookupMX(context.Context, string) ([]*net.MX, error) {
	return nil, &net.DNSError{Err: "i/o timeout", IsTimeout: true}
}
func (flakyDNS) LookupHost(context.Context, string) ([]string, error) {
	return nil, &net.DNSError{Err: "server misbehaving", IsTemporary: true}
}

func TestEmailUnverifiable(t *testing.T) {
	if got := code(ValidateEmail(context.Background(), flakyDNS{}, "a@red-xai.test")); got != "email_unverifiable" {
		t.Fatal(got)
	}
	nx := fakeDNS{}
	if got := code(ValidateEmail(context.Background(), nx, "a@red-xai.test")); got != "email_domain" {
		t.Fatal(got)
	}
}

func TestEmail(t *testing.T) {
	dns := fakeDNS{
		mx:    map[string][]*net.MX{"infected-nation.com": {{Host: "aspmx.l.google.com.", Pref: 1}}, "nullmx.io": {{Host: "."}}},
		hosts: map[string][]string{"business-a-only.dev": {"203.0.113.9"}},
	}
	cases := map[string]string{
		"":                            "email_required",
		"support@infected-nation.com": "",
		"Support@Infected-Nation.com": "",
		"ceo@business-a-only.dev":     "", // custom domain with only an A record
		"x@nullmx.io":                 "email_domain",
		"x@nowhere-at-all.dev":        "email_domain",
		"x@mailinator.com":            "email_disposable",
		"x@inbox.mailinator.com":      "email_disposable",
		"x@yopmail.com":               "email_disposable",
		"plainaddress":                "email_syntax",
		"a@b":                         "email_syntax",
		"a b@c.com":                   "email_syntax",
		"a..b@c.com":                  "email_syntax",
		".a@c.com":                    "email_syntax",
		"a@-c.com":                    "email_syntax",
		"Ann <a@c.com>":               "email_syntax",
		"a@c.com\r\nBcc: x@y.com":     "email_syntax",
		"a@c.c":                       "email_syntax",
		strings.Repeat("a", 65) + "@infected-nation.com": "email_syntax",
		"a@" + strings.Repeat("b", 250) + ".com":         "email_syntax",
	}
	for in, want := range cases {
		if got := code(ValidateEmail(context.Background(), dns, in)); got != want {
			t.Errorf("ValidateEmail(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestReservedExampleDomains(t *testing.T) {
	for _, d := range []string{"example.com", "EXAMPLE.net", "mail.example.org"} {
		if !IsReservedExample(d) {
			t.Errorf("%s should be reserved", d)
		}
	}
	for _, d := range []string{"notexample.com", "example.co", "gmail.com"} {
		if IsReservedExample(d) {
			t.Errorf("%s should not be reserved", d)
		}
	}
	if IsDisposable("example.com") {
		t.Error("example.com is no longer on the disposable list (production-only rule)")
	}
	ok := okDNS{}
	if got := code(ValidateEmail(context.Background(), ok, "a@example.com")); got != "" {
		t.Errorf("dev/test policy: %q", got)
	}
	if got := code(ValidateEmailWith(context.Background(), ok, "a@example.com", EmailPolicy{BlockReservedExamples: true})); got != "email_disposable" {
		t.Errorf("production policy: %q", got)
	}
}

type okDNS struct{}

func (okDNS) LookupMX(_ context.Context, n string) ([]*net.MX, error) {
	return []*net.MX{{Host: "mx." + n + ".", Pref: 1}}, nil
}
func (okDNS) LookupHost(context.Context, string) ([]string, error) { return nil, errors.New("none") }

func TestGendragoonQADisposableDomains(t *testing.T) {
	ok := okDNS{}
	for _, d := range []string{"10minutemail.co.uk", "inboxkitten.com", "trash-mail.com", "wegwerfmail.de"} {
		for _, dom := range []string{d, strings.ToUpper(d), "sub." + d} {
			if !IsDisposable(dom) {
				t.Errorf("%s should be disposable", dom)
			}
		}
		if got := code(ValidateEmail(context.Background(), ok, "someone@"+d)); got != "email_disposable" {
			t.Errorf("ValidateEmail(someone@%s) = %q, want email_disposable", d, got)
		}
	}
	for _, d := range []string{"minutemail.co.uk", "co.uk", "kitten.com", "mail.de"} {
		if IsDisposable(d) {
			t.Errorf("%s must not be caught by the new entries", d)
		}
	}
}
