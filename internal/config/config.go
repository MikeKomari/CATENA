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
}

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
