package config

import (
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func base() map[string]string {
	return map[string]string{"DATABASE_URL": "postgres://x"}
}

func TestDefaults(t *testing.T) {
	c, err := Load(env(base()))
	if err != nil {
		t.Fatal(err)
	}
	if c.RateLimitRPS != 20 || c.RateLimitBurst != 40 || c.SecureCookies() {
		t.Fatalf("unexpected defaults %+v", c)
	}
}

func TestDevTokenRefusedInProduction(t *testing.T) {
	m := base()
	m["APP_ENV"] = "production"
	m["DEV_SESSION_TOKEN"] = strings.Repeat("a", 64)
	m["GITHUB_CLIENT_ID"], m["GITHUB_CLIENT_SECRET"] = "id", "secret"
	m["PUBLIC_WEB_ORIGIN"] = "https://audit.example.com"
	_, err := Load(env(m))
	if err == nil || !strings.Contains(err.Error(), "DEV_SESSION_TOKEN") {
		t.Fatalf("expected refusal, got %v", err)
	}
}

func TestShortDevTokenRefused(t *testing.T) {
	m := base()
	m["DEV_SESSION_TOKEN"] = "short"
	if _, err := Load(env(m)); err == nil {
		t.Fatal("expected error")
	}
}

func TestProductionNeedsOAuthAndHTTPS(t *testing.T) {
	m := base()
	m["APP_ENV"] = "production"
	_, err := Load(env(m))
	if err == nil || !strings.Contains(err.Error(), "GITHUB_CLIENT_ID") || !strings.Contains(err.Error(), "https") {
		t.Fatalf("got %v", err)
	}
}

func TestSecureCookies(t *testing.T) {
	for origin, want := range map[string]bool{
		"http://localhost:3000":  false,
		"http://127.0.0.1:3000":  false,
		"https://localhost:3000": true,
		"http://example.com":     true,
	} {
		if got := (Config{PublicWebOrigin: origin}).SecureCookies(); got != want {
			t.Errorf("%s: got %v", origin, got)
		}
	}
}
