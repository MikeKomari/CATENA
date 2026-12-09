package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mikekomari/catena-audit/internal/account"
	"github.com/mikekomari/catena-audit/internal/auth"
	"github.com/mikekomari/catena-audit/internal/config"
	"github.com/mikekomari/catena-audit/internal/httpapi"
	"github.com/mikekomari/catena-audit/internal/testutil"
)

const origin = "http://localhost:3000"

func TestMain(m *testing.M) {
	code := m.Run()
	testutil.Stop()
	os.Exit(code)
}

type harness struct {
	t   *testing.T
	db  *testutil.DB
	api *httpapi.Server
	srv *httptest.Server
}

func newHarness(t *testing.T, mutate ...func(*config.Config)) *harness {
	t.Helper()
	d := testutil.NewDB(t)
	cfg := config.Config{
		AppEnv: "development", PublicWebOrigin: origin,
		RateLimitRPS: 1000, RateLimitBurst: 1000,
	}
	for _, m := range mutate {
		m(&cfg)
	}
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	api, err := httpapi.New(cfg, d.App, log)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(api.Routes())
	t.Cleanup(srv.Close)
	return &harness{t: t, db: d, api: api, srv: srv}
}

// signIn provisions a GitHub user directly (as the OAuth callback would) and
// returns a session token.
func (h *harness) signIn(githubID int64, login string) string {
	h.t.Helper()
	plain, hash, err := auth.NewSessionToken()
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := auth.SignIn(context.Background(), h.db.App, account.Identity{GitHubID: &githubID, Login: login}, hash, "github"); err != nil {
		h.t.Fatal(err)
	}
	return plain
}

type reqOpt func(*http.Request)

func withHeader(k, v string) reqOpt { return func(r *http.Request) { r.Header.Set(k, v) } }

func (h *harness) do(method, path, session string, body any, opts ...reqOpt) (*http.Response, []byte) {
	h.t.Helper()
	var rd io.Reader
	if body != nil {
		switch b := body.(type) {
		case []byte:
			rd = bytes.NewReader(b)
		case string:
			rd = bytes.NewReader([]byte(b))
		default:
			raw, _ := json.Marshal(b)
			rd = bytes.NewReader(raw)
		}
	}
	req, err := http.NewRequest(method, h.srv.URL+path, rd)
	if err != nil {
		h.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if session != "" {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: session})
	}
	if method != http.MethodGet {
		req.Header.Set("Origin", origin)
	}
	for _, o := range opts {
		o(req)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	out, _ := io.ReadAll(resp.Body)
	return resp, out
}

func decode[T any](t *testing.T, raw []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return v
}

type createdApp struct {
	App         struct{ ID string } `json:"app"`
	Environment struct{ ID string } `json:"environment"`
	Key         struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	} `json:"key"`
}

func (h *harness) createApp(session, name string) createdApp {
	h.t.Helper()
	resp, body := h.do(http.MethodPost, "/v1/apps", session, map[string]any{"name": name})
	if resp.StatusCode != http.StatusCreated {
		h.t.Fatalf("create app: %d %s", resp.StatusCode, body)
	}
	return decode[createdApp](h.t, body)
}

type ingestResp struct {
	Results []struct {
		Index   int    `json:"index"`
		EventID string `json:"event_id"`
		Status  string `json:"status"`
		Seq     int64  `json:"seq"`
		Error   *struct {
			Status int `json:"status"`
		} `json:"error"`
	} `json:"results"`
	Summary map[string]int `json:"summary"`
}

func (h *harness) ingest(key string, events ...map[string]any) (*http.Response, ingestResp) {
	h.t.Helper()
	resp, body := h.do(http.MethodPost, "/v1/events", "", map[string]any{"events": events}, withHeader("Authorization", "Bearer "+key))
	var out ingestResp
	if resp.StatusCode == http.StatusOK {
		out = decode[ingestResp](h.t, body)
	}
	return resp, out
}

func event(mut ...func(map[string]any)) map[string]any {
	id, _ := uuid.NewV7()
	e := map[string]any{
		"event_id":    id.String(),
		"occurred_at": time.Now().UTC().Add(-time.Second).Format(time.RFC3339Nano),
		"actor":       map[string]any{"type": "user", "id": "user_42", "display": "Ada"},
		"action":      "user.login",
		"target":      map[string]any{"type": "session", "id": "sess_1"},
		"outcome":     "success",
		"context":     map[string]any{"ip": "203.0.113.7"},
		"metadata":    map[string]any{"method": "totp"},
	}
	for _, m := range mut {
		m(e)
	}
	return e
}

type verifyResp struct {
	OK        bool   `json:"ok"`
	Checked   int64  `json:"checked"`
	HeadSeq   int64  `json:"head_seq"`
	BrokenSeq int64  `json:"broken_seq"`
	Reason    string `json:"reason"`
}

func (h *harness) verify(session, envID string) verifyResp {
	h.t.Helper()
	resp, body := h.do(http.MethodGet, "/v1/environments/"+envID+"/chain/verify", session, nil)
	if resp.StatusCode != http.StatusOK {
		h.t.Fatalf("verify: %d %s", resp.StatusCode, body)
	}
	return decode[verifyResp](h.t, body)
}
