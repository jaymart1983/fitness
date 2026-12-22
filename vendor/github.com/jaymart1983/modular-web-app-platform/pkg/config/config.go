// Package config loads and validates portable, fail-closed application configuration
// across Unraid, Cloudflare Containers, Cloud Run/ECS, and local Docker/Podman hosts.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var slugPattern = regexp.MustCompile(`^[a-z][a-z0-9]{1,15}$`)

// Config holds the canonical generic container configuration for any mwap app.
type Config struct {
	AppSlug             string
	AppName             string
	PublicOrigin        string
	PublicOriginURL     *url.URL
	ListenAddr          string
	SessionKey          []byte
	GoogleClientID      string
	GoogleClientSecret  string
	AllowedEmails       map[string]struct{}
	AdminEmails         map[string]struct{}
	SessionDays         int
	DevLogin            bool
	DatabaseURL         string
	DatabaseReadonlyURL string
	// Media storage: "local" (default, Unraid/local volume) or "s3" (Cloudflare R2 / AWS S3 / MinIO).
	MediaBackend      string
	MediaDir          string
	S3Endpoint        string
	S3Region          string
	S3Bucket          string
	S3AccessKeyID     string
	S3SecretAccessKey string
	S3PathStyle       bool

	// Background jobs: in-process ticker (Unraid/always-on) or external webhook cron (scale-to-zero cloud).
	JobCronSecret              string
	DisableInternalJobSchedule bool

	// Optional AI, Web Push, Comms, and WebRTC integrations.
	GeminiAPIKey        string
	GeminiModel         string
	VAPIDPublicKey      string
	VAPIDPrivateKey     string
	VAPIDSubject        string
	CommsSMSProvider    string
	CommsEmailProvider  string
	TelnyxAPIKey        string
	TelnyxFromNumber    string
	TelnyxFromEmail     string
	TelnyxPublicKey     string
	TelnyxWebhookSecret string
	ResendAPIKey        string
	ResendFromEmail     string
	ResendWebhookSecret string
	SignalAPIURL        string
	SignalFromNumber    string
	SignalWebhookSecret string
	TwilioAccountSID    string
	TwilioAuthToken     string
	TwilioFromNumber    string
	SMTPHost            string
	SMTPPort            string
	SMTPUser            string
	SMTPPass            string
	SMTPFromEmail       string
	RTCTurnTokenID      string
	RTCTurnAPIToken     string
	RTCStunURLs         string
	RTCTurnURL          string
	RTCTurnUsername     string
	RTCTurnCredential   string
}

// LoadFromEnv loads configuration from standard generic container environment variables
// and enforces fail-closed security invariants.
func LoadFromEnv() (*Config, error) {
	return Load(os.LookupEnv)
}

// Load parses and validates configuration using a custom lookup function (ideal for tests).
func Load(lookup func(string) (string, bool)) (*Config, error) {
	get := func(k, def string) string {
		if v, ok := lookup(k); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
		return def
	}

	sessionDays := 60
	if raw := get("AUTH_SESSION_DAYS", ""); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 365 {
			return nil, fmt.Errorf("AUTH_SESSION_DAYS must be an integer between 1 and 365")
		}
		sessionDays = n
	}

	devLogin := parseBool(get("AUTH_DEV_LOGIN", ""))

	listenAddr := get("APP_LISTEN_ADDR", "")
	if listenAddr == "" {
		if port := get("PORT", ""); port != "" {
			listenAddr = ":" + port
		} else {
			listenAddr = ":8080"
		}
	}

	mediaBackend := strings.ToLower(get("MEDIA_BACKEND", "local"))
	s3PathStyle := true
	if raw := get("S3_PATH_STYLE", ""); raw != "" {
		s3PathStyle = parseBool(raw)
	}

	cfg := &Config{
		AppSlug:                    strings.ToLower(get("APP_SLUG", "")),
		AppName:                    get("APP_NAME", ""),
		PublicOrigin:               strings.TrimRight(get("APP_PUBLIC_ORIGIN", ""), "/"),
		ListenAddr:                 listenAddr,
		SessionKey:                 []byte(get("APP_SESSION_KEY", "")),
		GoogleClientID:             get("GOOGLE_CLIENT_ID", ""),
		GoogleClientSecret:         get("GOOGLE_CLIENT_SECRET", ""),
		AllowedEmails:              parseEmailSet(get("AUTH_ALLOWED_EMAILS", "")),
		AdminEmails:                parseEmailSet(get("AUTH_ADMIN_EMAILS", "")),
		SessionDays:                sessionDays,
		DevLogin:                   devLogin,
		DatabaseURL:                get("DATABASE_URL", ""),
		DatabaseReadonlyURL:        get("DATABASE_READONLY_URL", ""),
		MediaBackend:               mediaBackend,
		MediaDir:                   get("MEDIA_DIR", "/data/media"),
		S3Endpoint:                 strings.TrimRight(get("S3_ENDPOINT", ""), "/"),
		S3Region:                   get("S3_REGION", "auto"),
		S3Bucket:                   get("S3_BUCKET", ""),
		S3AccessKeyID:              get("S3_ACCESS_KEY_ID", ""),
		S3SecretAccessKey:          get("S3_SECRET_ACCESS_KEY", ""),
		S3PathStyle:                s3PathStyle,
		JobCronSecret:              get("JOB_CRON_SECRET", ""),
		DisableInternalJobSchedule: parseBool(get("JOBS_DISABLE_INTERNAL_SCHEDULER", "")),
		GeminiAPIKey:               get("GEMINI_API_KEY", ""),
		GeminiModel:                get("GEMINI_MODEL", "gemini-2.5-flash"),
		VAPIDPublicKey:             get("VAPID_PUBLIC_KEY", ""),
		VAPIDPrivateKey:            get("VAPID_PRIVATE_KEY", ""),
		VAPIDSubject:               get("VAPID_SUBJECT", ""),
		CommsSMSProvider:           strings.ToLower(get("COMMS_SMS_PROVIDER", "telnyx")),
		CommsEmailProvider:         strings.ToLower(get("COMMS_EMAIL_PROVIDER", "telnyx")),
		TelnyxAPIKey:               get("TELNYX_API_KEY", ""),
		TelnyxFromNumber:           normalizeE164(get("TELNYX_FROM_NUMBER", get("TELNYX_PHONE_NUMBER", ""))),
		TelnyxFromEmail:            get("TELNYX_FROM_EMAIL", ""),
		TelnyxPublicKey:            get("TELNYX_PUBLIC_KEY", ""),
		TelnyxWebhookSecret:        get("TELNYX_WEBHOOK_SECRET", ""),
		ResendAPIKey:               get("RESEND_API_KEY", ""),
		ResendFromEmail:            get("RESEND_FROM_EMAIL", ""),
		ResendWebhookSecret:        get("RESEND_WEBHOOK_SECRET", ""),
		SignalAPIURL:               strings.TrimRight(get("SIGNAL_API_URL", ""), "/"),
		SignalFromNumber:           get("SIGNAL_FROM_NUMBER", ""),
		SignalWebhookSecret:        get("SIGNAL_WEBHOOK_SECRET", ""),
		TwilioAccountSID:           get("TWILIO_ACCOUNT_SID", ""),
		TwilioAuthToken:            get("TWILIO_AUTH_TOKEN", ""),
		TwilioFromNumber:           get("TWILIO_FROM_NUMBER", ""),
		SMTPHost:                   get("SMTP_HOST", ""),
		SMTPPort:                   get("SMTP_PORT", "587"),
		SMTPUser:                   get("SMTP_USER", ""),
		SMTPPass:                   get("SMTP_PASS", ""),
		SMTPFromEmail:              get("SMTP_FROM_EMAIL", ""),
		RTCTurnTokenID:             get("RTC_TURN_TOKEN_ID", ""),
		RTCTurnAPIToken:            get("RTC_TURN_API_TOKEN", ""),
		RTCStunURLs:                get("RTC_STUN_URLS", "stun:stun.cloudflare.com:3478,stun:stun.l.google.com:19302"),
		RTCTurnURL:                 get("RTC_TURN_URL", ""),
		RTCTurnUsername:            get("RTC_TURN_USERNAME", ""),
		RTCTurnCredential:          get("RTC_TURN_CREDENTIAL", ""),
	}

	// Admin emails are implicitly allowed.
	for email := range cfg.AdminEmails {
		cfg.AllowedEmails[email] = struct{}{}
	}

	if cfg.AppName == "" && cfg.AppSlug != "" {
		cfg.AppName = strings.ToUpper(cfg.AppSlug[:1]) + cfg.AppSlug[1:]
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Validate checks all fail-closed invariants.
func (c *Config) Validate() error {
	if !IsValidSlug(c.AppSlug) {
		return fmt.Errorf("APP_SLUG %q must match ^[a-z][a-z0-9]{1,15}$", c.AppSlug)
	}
	if c.PublicOrigin == "" {
		return errors.New("APP_PUBLIC_ORIGIN is required")
	}
	u, err := url.Parse(c.PublicOrigin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("APP_PUBLIC_ORIGIN %q must be a valid http(s) origin", c.PublicOrigin)
	}
	if u.Path != "" && u.Path != "/" {
		return fmt.Errorf("APP_PUBLIC_ORIGIN %q must not include a path", c.PublicOrigin)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("APP_PUBLIC_ORIGIN %q must not include query or fragment", c.PublicOrigin)
	}
	u.Path = ""
	c.PublicOriginURL = u
	c.PublicOrigin = u.Scheme + "://" + u.Host

	if len(c.SessionKey) < 32 {
		return errors.New("APP_SESSION_KEY must be at least 32 bytes")
	}

	if c.MediaBackend != "" && c.MediaBackend != "local" && c.MediaBackend != "s3" {
		return fmt.Errorf("MEDIA_BACKEND %q must be 'local' or 's3'", c.MediaBackend)
	}
	if c.MediaBackend == "s3" {
		if c.S3Endpoint == "" || c.S3Bucket == "" || c.S3AccessKeyID == "" || c.S3SecretAccessKey == "" {
			return errors.New("MEDIA_BACKEND=s3 requires S3_ENDPOINT, S3_BUCKET, S3_ACCESS_KEY_ID, and S3_SECRET_ACCESS_KEY")
		}
	}

	isLocal := IsLocalOrigin(u)
	if c.DevLogin && !isLocal {
		return fmt.Errorf("AUTH_DEV_LOGIN=1 is forbidden for non-localhost origin %q", c.PublicOrigin)
	}

	if !c.DevLogin {
		if c.GoogleClientID == "" {
			return errors.New("GOOGLE_CLIENT_ID is required in production")
		}
		if c.GoogleClientSecret == "" {
			return errors.New("GOOGLE_CLIENT_SECRET is required in production")
		}
		if len(c.AllowedEmails) == 0 {
			return errors.New("AUTH_ALLOWED_EMAILS must contain at least one email in production")
		}
	}

	return nil
}

// IsValidSlug validates a canonical lowercase app slug.
func IsValidSlug(slug string) bool {
	return slugPattern.MatchString(slug)
}

// IsLocalOrigin reports whether u points to localhost or 127.0.0.1.
func IsLocalOrigin(u *url.URL) bool {
	if u == nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "localhost" || h == "127.0.0.1"
}

// IsHTTPS reports whether the app's canonical public origin uses HTTPS.
func (c *Config) IsHTTPS() bool {
	return c.PublicOriginURL != nil && c.PublicOriginURL.Scheme == "https"
}

// SessionCookieName returns __Host-<slug>_session over HTTPS or <slug>_session on local HTTP.
func (c *Config) SessionCookieName() string {
	if c.IsHTTPS() {
		return "__Host-" + c.AppSlug + "_session"
	}
	return c.AppSlug + "_session"
}

// SessionTTL returns the configured sliding session duration.
func (c *Config) SessionTTL() time.Duration {
	days := c.SessionDays
	if days <= 0 {
		days = 60
	}
	return time.Duration(days) * 24 * time.Hour
}

// TokenPrefix returns a standardized per-app token prefix such as "<slug>_at_", "<slug>_rt_", "<slug>_pat_", or "<slug>_ext_".
func (c *Config) TokenPrefix(kind string) string {
	return c.AppSlug + "_" + kind + "_"
}

// CallbackURL returns the Google OIDC redirect URI derived from APP_PUBLIC_ORIGIN.
func (c *Config) CallbackURL() string {
	return c.PublicOrigin + "/auth/google/callback"
}

// MCPResourceURL returns the canonical MCP endpoint URL.
func (c *Config) MCPResourceURL() string {
	return c.PublicOrigin + "/mcp"
}

// IsAllowedEmail reports whether email (normalized lowercase) is allowlisted.
func (c *Config) IsAllowedEmail(email string) bool {
	_, ok := c.AllowedEmails[strings.ToLower(strings.TrimSpace(email))]
	return ok
}

// IsAdminEmail reports whether email (normalized lowercase) has admin privileges.
func (c *Config) IsAdminEmail(email string) bool {
	_, ok := c.AdminEmails[strings.ToLower(strings.TrimSpace(email))]
	return ok
}

func parseEmailSet(raw string) map[string]struct{} {
	out := make(map[string]struct{})
	for _, part := range strings.Split(raw, ",") {
		e := strings.ToLower(strings.TrimSpace(part))
		if e != "" {
			out[e] = struct{}{}
		}
	}
	return out
}

func parseBool(raw string) bool {
	return raw == "1" || strings.EqualFold(raw, "true") || strings.EqualFold(raw, "yes")
}

func normalizeE164(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(s, "+") {
		return s
	}
	var digits strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			digits.WriteRune(r)
		}
	}
	d := digits.String()
	if len(d) == 10 {
		return "+1" + d
	}
	if len(d) == 11 && strings.HasPrefix(d, "1") {
		return "+" + d
	}
	return s
}
