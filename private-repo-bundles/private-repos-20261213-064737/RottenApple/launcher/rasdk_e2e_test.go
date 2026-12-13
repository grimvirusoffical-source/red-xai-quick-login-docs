package launcher

import (
	"context"
	"testing"
	"time"

	"rottenapple/sdk/go/rasdk"
)

// The Go in-app SDK against a real Host: hello, settings, crash, analytics, notifications off by
// default, an undeclared service refused, Core Pay without a store.
func TestGoSDKAgainstTheHost(t *testing.T) {
	_, s := hostRaw(t, "launcher.settings", "analytics", "crash", "notifications", "corepay")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := rasdk.Dial(ctx, s.SockPath, "wrong-token"); !rasdk.IsCode(err, rasdk.ErrBadToken) {
		t.Fatalf("bad token: %v", err)
	}
	t.Setenv("RA_LAUNCHER_SOCK", s.SockPath)
	t.Setenv("RA_LAUNCH_TOKEN", s.Token)
	c, err := rasdk.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.Hello.App != "com.acme.hosted" {
		t.Fatalf("%+v", c.Hello)
	}
	if v, err := c.SettingGet(ctx, "difficulty"); err != nil || v != "easy" {
		t.Fatalf("%q %v", v, err)
	}
	if err := c.SettingSet(ctx, "difficulty", "hard"); err != nil {
		t.Fatal(err)
	}
	if all, err := c.SettingsList(ctx); err != nil || all["difficulty"] != "hard" {
		t.Fatalf("%v %v", all, err)
	}
	// crash reports and analytics are also off until the person allows them
	if _, err := c.CrashReport(ctx, "Boom", "it broke", []string{"main.go:1"}); !rasdk.IsCode(err, rasdk.ErrForbidden) {
		t.Fatalf("crash without consent: %v", err)
	}
	if err := c.AnalyticsEvent(ctx, "level_start", map[string]interface{}{"level": 1}); !rasdk.IsCode(err, rasdk.ErrForbidden) {
		t.Fatalf("analytics without consent: %v", err)
	}
	// notifications are off until the person allows them; nobody is asked here
	if ok, err := c.NotificationsRequest(ctx); err != nil || ok {
		t.Fatalf("granted without asking: %v %v", ok, err)
	}
	if err := c.NotificationSchedule(ctx, "n1", "Hi", "there", 0); !rasdk.IsCode(err, rasdk.ErrRefused) {
		t.Fatalf("schedule while off: %v", err)
	}
	if _, err := c.Player(ctx); !rasdk.IsCode(err, rasdk.ErrNotDeclared) {
		t.Fatalf("undeclared: %v", err)
	}
	if _, err := c.Purchase(ctx, "coins.100"); !rasdk.IsCode(err, rasdk.ErrNotAvailable) {
		t.Fatalf("no store: %v", err)
	}
}
