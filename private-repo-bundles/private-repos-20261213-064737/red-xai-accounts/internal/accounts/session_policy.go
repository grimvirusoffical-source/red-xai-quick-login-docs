package accounts

import (
	"strings"
	"time"
)

// Website sign-in persistence choices. Empty preserves the historical 30-day
// behavior for API clients that have not adopted the website selector yet.
const (
	RememberSession    = "session"
	Remember5Days      = "5d"
	Remember20Days     = "20d"
	Remember30Days     = "30d"
	RememberCustom     = "custom"
	RememberIndefinite = "indefinite"
)

type sessionPolicy struct {
	Mode         string
	Lifetime     time.Duration
	Idle         time.Duration
	NoExpiry     bool
	NoIdle       bool
	CookieMaxAge int
}

func normalizeSessionPolicy(mode string, customDays int) (sessionPolicy, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = Remember30Days
	}
	days := 0
	switch mode {
	case RememberSession:
		return sessionPolicy{Mode: mode, Lifetime: SessionLifetime, Idle: SessionIdle, CookieMaxAge: 0}, nil
	case Remember5Days:
		days = 5
	case Remember20Days:
		days = 20
	case Remember30Days:
		days = 30
	case RememberCustom:
		if customDays < 1 || customDays > 3650 {
			return sessionPolicy{}, ferr(400, "customDays", "remember_invalid", "Custom sign-in duration must be between 1 and 3,650 days.")
		}
		days = customDays
	case RememberIndefinite:
		// The server keeps this session until explicit revocation. Browsers may
		// impose their own maximum persistent-cookie lifetime, so use ten years
		// as the cookie request while keeping the server record revocation-only.
		return sessionPolicy{
			Mode: mode, NoExpiry: true, NoIdle: true,
			CookieMaxAge: int((3650 * 24 * time.Hour).Seconds()),
		}, nil
	default:
		return sessionPolicy{}, ferr(400, "remember", "remember_invalid", "Choose a valid stay-signed-in option.")
	}
	life := time.Duration(days) * 24 * time.Hour
	return sessionPolicy{Mode: mode, Lifetime: life, Idle: life, CookieMaxAge: int(life.Seconds())}, nil
}
