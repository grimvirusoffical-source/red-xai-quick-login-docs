// Package rules holds the Red-XAI Account rules. Every sign-up, quick sign-up, login and change goes through
// these functions on the server; the hosted page and the clients only mirror them as hints.
package rules

import (
	"strings"
	"time"
	"unicode"
)

// Limits (docs/API.md "Rules").
const (
	UsernameMin        = 8
	UsernameMax        = 32
	UsernameMinLetters = 3
	PasswordMin        = 12
	PasswordMax        = 665
	EmailMax           = 254
	// CentralMinAge is the minimum age for every Red-XAI app (Josh, 2026-10-19). Apps may raise it, never lower it.
	CentralMinAge = 13
	// AdultAge is the age at which an account is in the 18plus band (18+ content also needs Didit).
	AdultAge = 18
	// MaxAge is the upper end of the accepted DOB range.
	MaxAge = 100
)

// SafeSpecials is the documented set of special characters allowed in passwords: printable ASCII without
// space, quotes, backslash, backtick or angle brackets.
const SafeSpecials = "!#$%&()*+,-./:;=?@[]^_{|}~"

// Check is one requirement and whether it is met.
type Check struct {
	ID      string `json:"id"`
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// Error is a rule violation with a stable code and a message for the person.
type Error struct {
	Code    string `json:"error"`
	Message string `json:"message"`
	Field   string `json:"field,omitempty"`
	Status  int    `json:"-"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func fail(field, code, msg string) *Error {
	return &Error{Code: code, Message: msg, Field: field, Status: 400}
}

func isASCIILetter(r rune) bool { return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') }
func isDigit(r rune) bool       { return r >= '0' && r <= '9' }

// UsernameChecks lists every username requirement for s.
func UsernameChecks(s string) []Check {
	n := len([]rune(s))
	letters, okChars := 0, true
	for _, r := range s {
		switch {
		case isASCIILetter(r):
			letters++
		case isDigit(r), r == '_', r == '.', r == '-':
		default:
			okChars = false
		}
	}
	return []Check{
		{"length", n >= UsernameMin && n <= UsernameMax, "8 to 32 characters"},
		{"chars", okChars && n > 0, "only letters, numbers, underscore, dot and hyphen"},
		{"letters", letters >= UsernameMinLetters, "at least 3 letters"},
		{"edges", n > 0 && !isSep(s[0]) && !isSep(s[len(s)-1]), "does not start or end with _ - ."},
	}
}

func isSep(b byte) bool { return b == '_' || b == '-' || b == '.' }

// ValidateUsername returns the first broken username rule, or nil.
func ValidateUsername(s string) *Error {
	n := len([]rune(s))
	if n < UsernameMin {
		return fail("username", "username_short", "Usernames need at least 8 characters.")
	}
	if n > UsernameMax {
		return fail("username", "username_long", "Usernames can have at most 32 characters.")
	}
	c := UsernameChecks(s)
	if !c[1].OK {
		return fail("username", "username_chars", "Use only letters, numbers, underscore (_), dot (.) and hyphen (-).")
	}
	if !c[2].OK {
		return fail("username", "username_letters", "Usernames need at least 3 letters.")
	}
	if !c[3].OK {
		return fail("username", "username_edges", "Usernames cannot start or end with _ - or .")
	}
	return nil
}

// FoldUsername is the case-insensitive uniqueness key.
func FoldUsername(s string) string { return strings.ToLower(s) }

// PasswordChecks lists every password requirement for p.
func PasswordChecks(p string) []Check {
	n := len([]rune(p))
	var up, low, dig, spec, okChars = false, false, false, false, true
	for _, r := range p {
		switch {
		case r >= 'A' && r <= 'Z':
			up = true
		case r >= 'a' && r <= 'z':
			low = true
		case isDigit(r):
			dig = true
		case r < unicode.MaxASCII && strings.ContainsRune(SafeSpecials, r):
			spec = true
		default:
			okChars = false
		}
	}
	return []Check{
		{"length", n >= PasswordMin && n <= PasswordMax, "12 to 665 characters"},
		{"upper", up, "an uppercase letter"},
		{"lower", low, "a lowercase letter"},
		{"digit", dig, "a number"},
		{"special", spec, "a special character: " + SafeSpecials},
		{"chars", okChars && n > 0, "no spaces, quotes, backslashes, backticks or angle brackets"},
	}
}

// ValidatePassword returns the first broken password rule, or nil.
func ValidatePassword(p string) *Error {
	n := len([]rune(p))
	if n < PasswordMin {
		return fail("password", "password_short", "Passwords need at least 12 characters.")
	}
	if n > PasswordMax {
		return fail("password", "password_long", "Passwords can have at most 665 characters.")
	}
	c := PasswordChecks(p)
	codes := map[string]string{
		"upper":   "Add an uppercase letter.",
		"lower":   "Add a lowercase letter.",
		"digit":   "Add a number.",
		"special": "Add a special character from: " + SafeSpecials,
		"chars":   "Passwords can only use letters, numbers and these characters: " + SafeSpecials,
	}
	for _, k := range c[1:] {
		if !k.OK {
			return fail("password", "password_"+k.ID, codes[k.ID])
		}
	}
	return nil
}

// ParseDOB parses MM/DD/YYYY strictly and returns the date (UTC midnight).
func ParseDOB(s string) (time.Time, *Error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, fail("dob", "dob_required", "Enter your date of birth.")
	}
	if len(s) != 10 || s[2] != '/' || s[5] != '/' {
		return time.Time{}, fail("dob", "dob_format", "Enter your date of birth as MM/DD/YYYY.")
	}
	for i, r := range s {
		if i != 2 && i != 5 && !isDigit(r) {
			return time.Time{}, fail("dob", "dob_format", "Enter your date of birth as MM/DD/YYYY.")
		}
	}
	d, err := time.Parse("01/02/2006", s)
	if err != nil {
		return time.Time{}, fail("dob", "dob_invalid", "That date does not exist.")
	}
	return d, nil
}

// AgeOn is the age in whole years on day now. A 29 February birthday counts on 1 March in common years.
func AgeOn(dob, now time.Time) int {
	now = now.UTC()
	y := now.Year() - dob.Year()
	if now.Month() < dob.Month() || (now.Month() == dob.Month() && now.Day() < dob.Day()) {
		y--
	}
	return y
}

// EffectiveMinAge is the minimum age that applies to an app: never below CentralMinAge.
func EffectiveMinAge(appMin int) int {
	if appMin < CentralMinAge {
		return CentralMinAge
	}
	return appMin
}

// ValidateDOB checks a MM/DD/YYYY birth date against the 0..100 range and the app minimum age. It returns the
// ISO date (YYYY-MM-DD) to store and the current age.
func ValidateDOB(s string, appMin int, now time.Time) (iso string, age int, e *Error) {
	d, e := ParseDOB(s)
	if e != nil {
		return "", 0, e
	}
	if d.After(now.UTC()) {
		return "", 0, fail("dob", "dob_range", "Your date of birth cannot be in the future.")
	}
	age = AgeOn(d, now)
	if age < 0 || age > MaxAge {
		return "", age, fail("dob", "dob_range", "Your age must be between 0 and 100.")
	}
	min := EffectiveMinAge(appMin)
	if age < min {
		e := fail("dob", "under_min_age", ageMsg(min))
		e.Status = 403
		return "", age, e
	}
	return d.Format("2006-01-02"), age, nil
}

func ageMsg(min int) string {
	if min == CentralMinAge {
		return "You must be at least 13 years old to create a Red-XAI Account."
	}
	return "You must be at least " + itoa(min) + " years old to use this app."
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		b = append([]byte{'-'}, b...)
	}
	return string(b)
}

// AgeFromISO computes the current age from a stored YYYY-MM-DD date.
func AgeFromISO(iso string, now time.Time) int {
	d, err := time.Parse("2006-01-02", iso)
	if err != nil {
		return -1
	}
	return AgeOn(d, now)
}

// Band is the age band for an age: "13to17" or "18plus" (no account is under 13).
func Band(age int) string {
	if age >= AdultAge {
		return "18plus"
	}
	if age >= CentralMinAge {
		return "13to17"
	}
	return "under13"
}

// Messages shown on every sign-up path.
const (
	FalseInfoWarning = "Enter true information. If you give false information (name, email or date of birth), Red-XAI cannot verify you and your account cannot be recovered."
	No2FAWarning     = "Without two-factor authentication your account is protected only by your password. Red-XAI LLC is not responsible if your account is compromised."
)
