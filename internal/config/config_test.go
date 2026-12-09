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

func TestCheckpointSettings(t *testing.T) {
	c, err := Load(env(base()))
	if err != nil || c.CheckpointsEnabled() || c.CheckpointInterval.String() != "1h0m0s" {
		t.Fatalf("defaults: %+v %v", c, err)
	}

	m := base()
	m["CHECKPOINT_SIGNING_KEY"] = "BwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwc=" // 32 bytes of 0x07
	m["CHECKPOINT_INTERVAL"] = "15m"
	c, err = Load(env(m))
	if err != nil || !c.CheckpointsEnabled() || c.CheckpointInterval.Minutes() != 15 {
		t.Fatalf("set: %+v %v", c, err)
	}

	m["CHECKPOINT_SIGNING_KEY"] = "c2hvcnQ="
	if _, err := Load(env(m)); err == nil || strings.Contains(err.Error(), "c2hvcnQ") {
		t.Fatalf("short key must be refused without echoing it: %v", err)
	}
	m["CHECKPOINT_SIGNING_KEY"] = ""
	for _, bad := range []string{"10s", "soon", "-1h"} {
		m["CHECKPOINT_INTERVAL"] = bad
		if _, err := Load(env(m)); err == nil {
			t.Errorf("interval %q accepted", bad)
		}
	}
	m["CHECKPOINT_INTERVAL"] = "0"
	if c, err := Load(env(m)); err != nil || c.CheckpointInterval != 0 {
		t.Fatalf("0 should disable the loop: %v", err)
	}
}
