package mail

import (
	"fmt"
	"strconv"
	"strings"
)

// Environment variables that override the default (Gmail) submission settings. All optional; when none are
// set, ConfigFromEnv returns DefaultInfectedNation() unchanged. The password itself is never one of them:
// MAIL_PASSWORD_ENV only names the variable that holds it (default SUPPORT_EMAIL_PASSWORD).
//
//	MAIL_HOST, MAIL_PORT, MAIL_SECURITY (starttls|tls), MAIL_USER, MAIL_PASSWORD_ENV, MAIL_FROM,
//	MAIL_FROM_NAME, MAIL_REPLY_TO
//
// Cloudflare Email Sending example: MAIL_HOST=smtp.mx.cloudflare.net MAIL_PORT=465 MAIL_SECURITY=tls
// MAIL_USER=api_token MAIL_PASSWORD_ENV=CF_EMAIL_SENDING_TOKEN MAIL_FROM=InfectedSupport@red-xai.com
// MAIL_REPLY_TO=support@infected-nation.com
func ConfigFromEnv(getenv func(string) string, fromName string) (Config, error) {
	cfg := DefaultInfectedNation()
	if fromName != "" {
		cfg.FromName = fromName
	}
	get := func(k string) string { return strings.TrimSpace(getenv(k)) }
	if v := get("MAIL_HOST"); v != "" {
		cfg.Host = v
		// A different server means the Gmail port/security/user defaults no longer apply.
		cfg.Port, cfg.Security = 0, ""
		cfg.Username = ""
	}
	if v := get("MAIL_PORT"); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil || p <= 0 || p > 65535 {
			return Config{}, fmt.Errorf("mail: MAIL_PORT %q is not a port", v)
		}
		cfg.Port = p
	}
	if v := get("MAIL_SECURITY"); v != "" {
		cfg.Security = strings.ToLower(v)
	} else if cfg.Security == "" && cfg.Port == 465 {
		cfg.Security = "tls"
	}
	if v := get("MAIL_FROM"); v != "" {
		cfg.From = v
		if get("MAIL_USER") == "" && get("MAIL_HOST") == "" {
			cfg.Username = v
		}
	}
	if v := get("MAIL_USER"); v != "" {
		cfg.Username = v
	}
	if v := get("MAIL_PASSWORD_ENV"); v != "" {
		if strings.ContainsAny(v, " =\r\n") {
			return Config{}, fmt.Errorf("mail: MAIL_PASSWORD_ENV must be a variable name")
		}
		cfg.PasswordEnv = v
	}
	if v := get("MAIL_FROM_NAME"); v != "" {
		cfg.FromName = v
	}
	if v := get("MAIL_REPLY_TO"); v != "" {
		cfg.ReplyTo = v
	}
	return cfg, nil
}
