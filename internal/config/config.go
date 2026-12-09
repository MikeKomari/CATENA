// Package config reads the API's settings from environment variables and
// refuses unsafe combinations.
package config

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Config is the API server configuration.
type Config struct {
	AppEnv          string // development | production
	HTTPAddr        string
	PublicWebOrigin string
	DatabaseURL     string
	LogLevel        slog.Level

	GitHubClientID     string
	GitHubClientSecret string
	// Overridable for tests; default to github.com.
	GitHubAuthURL  string
	GitHubTokenURL string
	GitHubAPIURL   string

	DevSessionToken string

	RateLimitRPS   float64
	RateLimitBurst int

	// CheckpointSeed is the 32-byte Ed25519 seed from CHECKPOINT_SIGNING_KEY
	// (base64). Nil turns checkpoints off (ADR 0011). Never log it.
	CheckpointSeed []byte
	// CheckpointInterval is how often heads are checkpointed; 0 disables the loop.
	CheckpointInterval time.Duration

	// Publishing checkpoints to a GitHub repository (ADR 0012). Empty repo
	// means off. PublishToken is a secret: never log it.
	PublishRepo   string
	PublishBranch string
	PublishToken  string

	// AlertWebhookURL receives security alerts (ADR 0013). A secret: never log it.
	AlertWebhookURL string
	// AlertSilenceAfter: alert when a live environment has had no events for
	// this long (ADR 0014). 0 disables.
	AlertSilenceAfter time.Duration
}

// PublishEnabled reports whether checkpoints are copied to GitHub.
func (c Config) PublishEnabled() bool { return c.PublishRepo != "" && c.PublishToken != "" }

var (
	repoPattern   = regexp.MustCompile(`^[A-Za-z0-9-]{1,39}/[A-Za-z0-9._-]{1,100}$`)
	branchPattern = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,100}$`)
)

// CheckpointsEnabled reports whether a signing key is configured.
func (c Config) CheckpointsEnabled() bool { return len(c.CheckpointSeed) == ed25519.SeedSize }

// Production reports whether APP_ENV=production.
func (c Config) Production() bool { return c.AppEnv == "production" }

// OAuthEnabled reports whether GitHub sign-in is configured.
func (c Config) OAuthEnabled() bool { return c.GitHubClientID != "" && c.GitHubClientSecret != "" }

// SecureCookies is false only when the dashboard is served over plain HTTP on localhost.
func (c Config) SecureCookies() bool {
	u, err := url.Parse(c.PublicWebOrigin)
	if err != nil {
		return true
	}
	host := u.Hostname()
	return u.Scheme != "http" || (host != "localhost" && host != "127.0.0.1" && host != "::1")
}

// Load reads the environment. getenv is os.Getenv in production; tests pass a map lookup.
func Load(getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	get := func(k, def string) string {
		if v := strings.TrimSpace(getenv(k)); v != "" {
			return v
		}
		return def
	}
	c := Config{
		AppEnv:             get("APP_ENV", "development"),
		HTTPAddr:           get("HTTP_ADDR", ":8080"),
		PublicWebOrigin:    strings.TrimRight(get("PUBLIC_WEB_ORIGIN", "http://localhost:3000"), "/"),
		DatabaseURL:        get("DATABASE_URL", ""),
		GitHubClientID:     get("GITHUB_CLIENT_ID", ""),
		GitHubClientSecret: get("GITHUB_CLIENT_SECRET", ""),
		GitHubAuthURL:      get("GITHUB_AUTH_URL", "https://github.com/login/oauth/authorize"),
		GitHubTokenURL:     get("GITHUB_TOKEN_URL", "https://github.com/login/oauth/access_token"),
		GitHubAPIURL:       strings.TrimRight(get("GITHUB_API_URL", "https://api.github.com"), "/"),
		DevSessionToken:    get("DEV_SESSION_TOKEN", ""),
	}
	var errs []error
	switch c.AppEnv {
	case "development", "production":
	default:
		errs = append(errs, fmt.Errorf("APP_ENV must be development or production, got %q", c.AppEnv))
	}
	if err := c.LogLevel.UnmarshalText([]byte(get("LOG_LEVEL", "info"))); err != nil {
		errs = append(errs, fmt.Errorf("LOG_LEVEL: %w", err))
	}
	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	if u, err := url.Parse(c.PublicWebOrigin); err != nil || u.Scheme == "" || u.Host == "" {
		errs = append(errs, errors.New("PUBLIC_WEB_ORIGIN must be an origin like https://audit.example.com"))
	}
	rps, err := strconv.ParseFloat(get("RATE_LIMIT_RPS", "20"), 64)
	if err != nil || rps <= 0 {
		errs = append(errs, errors.New("RATE_LIMIT_RPS must be a positive number"))
	}
	burst, err := strconv.Atoi(get("RATE_LIMIT_BURST", "40"))
	if err != nil || burst < 1 {
		errs = append(errs, errors.New("RATE_LIMIT_BURST must be a positive integer"))
	}
	c.RateLimitRPS, c.RateLimitBurst = rps, burst

	if v := get("CHECKPOINT_SIGNING_KEY", ""); v != "" {
		seed, err := base64.StdEncoding.DecodeString(v)
		if err != nil || len(seed) != ed25519.SeedSize {
			// The value itself is never echoed: it is a private key.
			errs = append(errs, errors.New("CHECKPOINT_SIGNING_KEY must be 32 bytes, base64 encoded (openssl rand -base64 32)"))
		} else {
			c.CheckpointSeed = seed
		}
	}
	interval, err := time.ParseDuration(get("CHECKPOINT_INTERVAL", "1h"))
	if err != nil || (interval != 0 && interval < time.Minute) {
		errs = append(errs, errors.New("CHECKPOINT_INTERVAL must be a duration of at least 1m, or 0 to disable"))
	}
	c.CheckpointInterval = interval

	c.PublishRepo = get("CHECKPOINT_PUBLISH_REPO", "")
	c.PublishToken = get("CHECKPOINT_PUBLISH_TOKEN", "")
	c.PublishBranch = get("CHECKPOINT_PUBLISH_BRANCH", "main")
	switch {
	case c.PublishRepo == "" && c.PublishToken == "":
	case c.PublishRepo == "" || c.PublishToken == "":
		errs = append(errs, errors.New("set both CHECKPOINT_PUBLISH_REPO and CHECKPOINT_PUBLISH_TOKEN, or neither"))
	case !repoPattern.MatchString(c.PublishRepo):
		errs = append(errs, errors.New("CHECKPOINT_PUBLISH_REPO must look like owner/name"))
	case !c.CheckpointsEnabled():
		errs = append(errs, errors.New("CHECKPOINT_PUBLISH_REPO needs CHECKPOINT_SIGNING_KEY: there is nothing to publish without signed checkpoints"))
	}
	if v := get("ALERT_WEBHOOK_URL", ""); v != "" {
		// The URL embeds the channel's secret, so it is never echoed.
		u, err := url.Parse(v)
		switch {
		case err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http"):
			errs = append(errs, errors.New("ALERT_WEBHOOK_URL must be an http(s) URL"))
		case c.Production() && u.Scheme != "https":
			errs = append(errs, errors.New("ALERT_WEBHOOK_URL must be https when APP_ENV=production"))
		default:
			c.AlertWebhookURL = v
		}
	}
	silence, err := time.ParseDuration(get("ALERT_SILENCE_AFTER", "48h"))
	if err != nil || (silence != 0 && silence < time.Hour) {
		errs = append(errs, errors.New("ALERT_SILENCE_AFTER must be a duration of at least 1h, or 0 to disable"))
	}
	c.AlertSilenceAfter = silence
	if !branchPattern.MatchString(c.PublishBranch) {
		errs = append(errs, errors.New("CHECKPOINT_PUBLISH_BRANCH must be a plain branch name"))
	}

	// ADR 0009: the static dev session must never exist in production.
	if c.DevSessionToken != "" {
		if c.Production() {
			errs = append(errs, errors.New("DEV_SESSION_TOKEN must not be set when APP_ENV=production"))
		}
		if len(c.DevSessionToken) < 32 {
			errs = append(errs, errors.New("DEV_SESSION_TOKEN must be at least 32 characters"))
		}
	}
	if c.Production() {
		if !c.OAuthEnabled() {
			errs = append(errs, errors.New("GITHUB_CLIENT_ID and GITHUB_CLIENT_SECRET are required when APP_ENV=production"))
		}
		if !c.SecureCookies() {
			errs = append(errs, errors.New("PUBLIC_WEB_ORIGIN must be https when APP_ENV=production"))
		}
	}
	return c, errors.Join(errs...)
}
