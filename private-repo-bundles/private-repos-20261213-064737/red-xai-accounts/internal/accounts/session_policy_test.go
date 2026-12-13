package accounts

import (
	"testing"
	"time"
)

func TestNormalizeSessionPolicy(t *testing.T) {
	tests := []struct {
		mode string
		days int
		wantAge int
		noExpiry bool
	}{
		{RememberSession, 0, 0, false},
		{Remember5Days, 0, int((5 * 24 * time.Hour).Seconds()), false},
		{Remember20Days, 0, int((20 * 24 * time.Hour).Seconds()), false},
		{Remember30Days, 0, int((30 * 24 * time.Hour).Seconds()), false},
		{RememberCustom, 3650, int((3650 * 24 * time.Hour).Seconds()), false},
		{RememberIndefinite, 0, int((3650 * 24 * time.Hour).Seconds()), true},
	}
	for _, tt := range tests {
		p, err := normalizeSessionPolicy(tt.mode, tt.days)
		if err != nil { t.Fatalf("%s: %v", tt.mode, err) }
		if p.CookieMaxAge != tt.wantAge || p.NoExpiry != tt.noExpiry {
			t.Fatalf("%s: got age=%d noExpiry=%v", tt.mode, p.CookieMaxAge, p.NoExpiry)
		}
	}
	if _, err := normalizeSessionPolicy(RememberCustom, 0); err == nil {
		t.Fatal("custom zero days must fail")
	}
	if _, err := normalizeSessionPolicy("forever-and-ever", 0); err == nil {
		t.Fatal("unknown policy must fail")
	}
}
