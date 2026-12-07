package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/mikekomari/catena-audit/internal/auth"
	"github.com/mikekomari/catena-audit/internal/config"
)

type list[T any] struct {
	Data       []T     `json:"data"`
	NextCursor *string `json:"next_cursor"`
}

type eventOut struct {
	Seq      int64           `json:"seq"`
	EventID  string          `json:"event_id"`
	Action   string          `json:"action"`
	Outcome  string          `json:"outcome"`
	Actor    map[string]any  `json:"actor"`
	Target   map[string]any  `json:"target"`
	Metadata json.RawMessage `json:"metadata"`
	PrevHash string          `json:"prev_hash"`
	Hash     string          `json:"hash"`
}

func TestOtherWorkspaceGets404(t *testing.T) {
	h := newHarness(t)
	alice := h.signIn(1, "alice")
	bob := h.signIn(2, "bob")
	app := h.createApp(alice, "CHROMIQ")
	env := app.Environment.ID

	gets := []string{
		"/v1/apps/" + app.App.ID,
		"/v1/apps/" + app.App.ID + "/environments",
		"/v1/environments/" + env + "/keys",
		"/v1/environments/" + env + "/status",
		"/v1/environments/" + env + "/events",
		"/v1/environments/" + env + "/chain/verify",
	}
	for _, p := range gets {
		if resp, _ := h.do(http.MethodGet, p, bob, nil); resp.StatusCode != 404 {
			t.Errorf("GET %s as bob: %d", p, resp.StatusCode)
		}
		if resp, _ := h.do(http.MethodGet, p, alice, nil); resp.StatusCode != 200 {
			t.Errorf("GET %s as alice: %d", p, resp.StatusCode)
		}
	}
	posts := []string{
		"/v1/apps/" + app.App.ID + "/environments",
		"/v1/environments/" + env + "/keys",
		"/v1/environments/" + env + "/test-event",
		"/v1/keys/" + app.Key.ID + "/revoke",
	}
	for _, p := range posts {
		if resp, _ := h.do(http.MethodPost, p, bob, map[string]any{"name": "dev"}); resp.StatusCode != 404 {
			t.Errorf("POST %s as bob: %d", p, resp.StatusCode)
		}
	}
	// Bob's app list does not include Alice's app.
	_, body := h.do(http.MethodGet, "/v1/apps", bob, nil)
	if strings.Contains(string(body), app.App.ID) {
		t.Fatal("bob sees alice's app")
	}
	// Malformed ids are 404 too.
	if resp, _ := h.do(http.MethodGet, "/v1/apps/not-a-uuid", alice, nil); resp.StatusCode != 404 {
		t.Errorf("malformed id: %d", resp.StatusCode)
	}
}

func TestSelfAuditRecordsActionsInSystemApp(t *testing.T) {
	h := newHarness(t)
	s := h.signIn(1, "ada")
	app := h.createApp(s, "CHROMIQ")
	h.do(http.MethodPost, "/v1/keys/"+app.Key.ID+"/revoke", s, nil)

	_, body := h.do(http.MethodGet, "/v1/apps", s, nil)
	apps := decode[list[struct {
		ID       string `json:"id"`
		Slug     string `json:"slug"`
		IsSystem bool   `json:"is_system"`
	}]](t, body)
	var sysID string
	for _, a := range apps.Data {
		if a.IsSystem {
			sysID = a.ID
			if a.Slug != "catena-audit" {
				t.Fatalf("system slug %q", a.Slug)
			}
		}
	}
	if sysID == "" {
		t.Fatal("no system app")
	}
	_, body = h.do(http.MethodGet, "/v1/apps/"+sysID+"/environments", s, nil)
	envs := decode[list[struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}]](t, body)
	if len(envs.Data) != 1 || envs.Data[0].Name != "prod" {
		t.Fatalf("system envs: %+v", envs)
	}
	sysEnv := envs.Data[0].ID
	_, body = h.do(http.MethodGet, "/v1/environments/"+sysEnv+"/events?limit=200", s, nil)
	events := decode[list[eventOut]](t, body)
	var actions []string
	for i := len(events.Data) - 1; i >= 0; i-- {
		actions = append(actions, events.Data[i].Action)
	}
	want := "user.signed_in,app.created,api_key.created,api_key.revoked"
	if strings.Join(actions, ",") != want {
		t.Fatalf("self-audit actions %v, want %s", actions, want)
	}
	if v := h.verify(s, sysEnv); !v.OK || v.Checked != 4 {
		t.Fatalf("system chain: %+v", v)
	}
	// The system app accepts no keys and no environments.
	if resp, _ := h.do(http.MethodPost, "/v1/environments/"+sysEnv+"/keys", s, nil); resp.StatusCode != 422 {
		t.Errorf("system key: %d", resp.StatusCode)
	}
	if resp, _ := h.do(http.MethodPost, "/v1/apps/"+sysID+"/environments", s, map[string]any{"name": "dev"}); resp.StatusCode != 422 {
		t.Errorf("system env: %d", resp.StatusCode)
	}
}

func TestKeyLimitAndRotation(t *testing.T) {
	h := newHarness(t)
	s := h.signIn(1, "ada")
	app := h.createApp(s, "CHROMIQ")
	path := "/v1/environments/" + app.Environment.ID + "/keys"
	resp, body := h.do(http.MethodPost, path, s, nil)
	if resp.StatusCode != 201 {
		t.Fatalf("second key: %d %s", resp.StatusCode, body)
	}
	second := decode[struct {
		Key    string `json:"key"`
		EnvVar string `json:"env_var"`
	}](t, body)
	if second.EnvVar != "CATENA_API_KEY" || !strings.HasPrefix(second.Key, "ctn_live_") {
		t.Fatalf("created key: %+v", second)
	}
	if resp, _ := h.do(http.MethodPost, path, s, nil); resp.StatusCode != 409 {
		t.Fatalf("third key: %d", resp.StatusCode)
	}
	// Rotation: revoke the old key, the new one keeps working, a new slot opens.
	h.do(http.MethodPost, "/v1/keys/"+app.Key.ID+"/revoke", s, nil)
	if resp, _ := h.ingest(second.Key, event()); resp.StatusCode != 200 {
		t.Fatalf("new key: %d", resp.StatusCode)
	}
	if resp, _ := h.do(http.MethodPost, path, s, nil); resp.StatusCode != 201 {
		t.Fatalf("after revoke: %d", resp.StatusCode)
	}
	_, body = h.do(http.MethodGet, path, s, nil)
	if strings.Contains(string(body), `"key":`) || strings.Contains(string(body), second.Key) {
		t.Fatal("key list exposes a full key")
	}
	if n := len(decode[list[map[string]any]](t, body).Data); n != 3 {
		t.Fatalf("listed %d keys", n)
	}
}

func TestTestEnvironmentGetsTestKeys(t *testing.T) {
	h := newHarness(t)
	s := h.signIn(1, "ada")
	resp, body := h.do(http.MethodPost, "/v1/apps", s, map[string]any{"name": "LEXI", "environment": map[string]any{"name": "staging", "kind": "test"}})
	if resp.StatusCode != 201 || !strings.Contains(string(body), `"key":"ctn_test_`) {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	app := decode[createdApp](t, body)
	resp, _ = h.do(http.MethodPost, "/v1/apps/"+app.App.ID+"/environments", s, map[string]any{"name": "staging"})
	if resp.StatusCode != 409 {
		t.Fatalf("duplicate env name: %d", resp.StatusCode)
	}
	resp, _ = h.do(http.MethodPost, "/v1/apps", s, map[string]any{"name": "Lexi!"})
	if resp.StatusCode != 409 {
		t.Fatalf("duplicate slug: %d", resp.StatusCode)
	}
	resp, body = h.do(http.MethodPost, "/v1/apps", s, map[string]any{"name": "", "environment": map[string]any{"kind": "prod"}})
	if resp.StatusCode != 422 || !strings.Contains(string(body), "/environment/kind") {
		t.Fatalf("validation: %d %s", resp.StatusCode, body)
	}
	if resp, _ := h.do(http.MethodPost, "/v1/apps", s, map[string]any{"name": "x", "workspace_id": "other"}); resp.StatusCode != 400 {
		t.Fatalf("unknown field: %d", resp.StatusCode)
	}
}

func TestOriginCheckAndSessionRequired(t *testing.T) {
	h := newHarness(t)
	s := h.signIn(1, "ada")
	if resp, _ := h.do(http.MethodPost, "/v1/apps", s, map[string]any{"name": "x"}, withHeader("Origin", "https://evil.example")); resp.StatusCode != 403 {
		t.Fatalf("foreign origin: %d", resp.StatusCode)
	}
	noOrigin := func(r *http.Request) { r.Header.Del("Origin") }
	if resp, _ := h.do(http.MethodPost, "/v1/apps", s, map[string]any{"name": "x"}, noOrigin); resp.StatusCode != 403 {
		t.Fatalf("no origin: %d", resp.StatusCode)
	}
	if resp, _ := h.do(http.MethodGet, "/v1/me", "", nil); resp.StatusCode != 401 {
		t.Fatalf("no session: %d", resp.StatusCode)
	}
	if resp, _ := h.do(http.MethodGet, "/v1/me", "forged-token", nil); resp.StatusCode != 401 {
		t.Fatalf("forged session: %d", resp.StatusCode)
	}
	resp, body := h.do(http.MethodGet, "/v1/me", s, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"role":"owner"`) {
		t.Fatalf("me: %d %s", resp.StatusCode, body)
	}
	// Logout deletes the session server-side.
	if resp, _ := h.do(http.MethodPost, "/auth/logout", s, nil); resp.StatusCode != 204 {
		t.Fatalf("logout: %d", resp.StatusCode)
	}
	if resp, _ := h.do(http.MethodGet, "/v1/me", s, nil); resp.StatusCode != 401 {
		t.Fatalf("after logout: %d", resp.StatusCode)
	}
}

func TestEventFiltersPaginationAndDetail(t *testing.T) {
	h := newHarness(t)
	s := h.signIn(1, "ada")
	app := h.createApp(s, "CHROMIQ")
	batch := []map[string]any{
		event(func(m map[string]any) { m["actor"] = map[string]any{"type": "user", "id": "u1"} }),
		event(func(m map[string]any) { m["action"] = "invoice.delete"; m["outcome"] = "failure" }),
		event(func(m map[string]any) { m["target"] = map[string]any{"type": "invoice", "id": "inv_7"} }),
		event(func(m map[string]any) { m["occurred_at"] = "2025-01-01T00:00:00Z" }),
		event(),
	}
	h.ingest(app.Key.Key, batch...)
	base := "/v1/environments/" + app.Environment.ID + "/events"
	count := func(q string) int {
		resp, body := h.do(http.MethodGet, base+q, s, nil)
		if resp.StatusCode != 200 {
			t.Fatalf("%s: %d %s", q, resp.StatusCode, body)
		}
		return len(decode[list[eventOut]](t, body).Data)
	}
	cases := map[string]int{
		"":                                     5,
		"?actor_id=u1":                         1,
		"?action=invoice.delete":               1,
		"?outcome=failure":                     1,
		"?outcome=success":                     4,
		"?target_type=invoice&target_id=inv_7": 1,
		"?target_type=invoice&target_id=nope":  0,
		"?to=" + url.QueryEscape("2025-06-01T00:00:00Z"):   1,
		"?from=" + url.QueryEscape("2025-06-01T00:00:00Z"): 4,
	}
	for q, want := range cases {
		if got := count(q); got != want {
			t.Errorf("%q: got %d want %d", q, got, want)
		}
	}
	for _, bad := range []string{"?limit=0", "?limit=201", "?outcome=maybe", "?from=yesterday", "?cursor=bm9wZQ", "?cursor=c2VxOi0x"} {
		if resp, _ := h.do(http.MethodGet, base+bad, s, nil); resp.StatusCode != 400 {
			t.Errorf("%s: %d", bad, resp.StatusCode)
		}
	}

	// Paginate two at a time, newest first, with no gaps or repeats.
	var seqs []int64
	cursor := ""
	for {
		q := "?limit=2"
		if cursor != "" {
			q += "&cursor=" + url.QueryEscape(cursor)
		}
		_, body := h.do(http.MethodGet, base+q, s, nil)
		page := decode[list[eventOut]](t, body)
		for _, e := range page.Data {
			seqs = append(seqs, e.Seq)
		}
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}
	if len(seqs) != 5 || seqs[0] != 5 || seqs[4] != 1 {
		t.Fatalf("pagination seqs %v", seqs)
	}

	// Detail by event_id includes seq and hashes.
	id := batch[2]["event_id"].(string)
	resp, body := h.do(http.MethodGet, base+"/"+id, s, nil)
	ev := decode[eventOut](t, body)
	if resp.StatusCode != 200 || ev.Seq != 3 || len(ev.Hash) != 64 || len(ev.PrevHash) != 64 || string(ev.Metadata) != `{"method":"totp"}` {
		t.Fatalf("detail: %d %s", resp.StatusCode, body)
	}
	if resp, _ := h.do(http.MethodGet, base+"/01938f5e-7a1c-7b2e-9c4d-000000000000", s, nil); resp.StatusCode != 404 {
		t.Fatalf("missing event: %d", resp.StatusCode)
	}
}

func TestStatusAndTestEvent(t *testing.T) {
	h := newHarness(t)
	s := h.signIn(1, "ada")
	app := h.createApp(s, "CHROMIQ")
	statusPath := "/v1/environments/" + app.Environment.ID + "/status"
	type status struct {
		EventCount      int64   `json:"event_count"`
		FirstEventAt    *string `json:"first_event_at"`
		FirstAppEventAt *string `json:"first_app_event_at"`
		LastEventAt     *string `json:"last_event_at"`
	}
	_, body := h.do(http.MethodGet, statusPath, s, nil)
	if st := decode[status](t, body); st.EventCount != 0 || st.FirstEventAt != nil || st.FirstAppEventAt != nil {
		t.Fatalf("empty status: %s", body)
	}
	resp, body := h.do(http.MethodPost, "/v1/environments/"+app.Environment.ID+"/test-event", s, nil)
	if resp.StatusCode != 201 || !strings.Contains(string(body), `"action":"catena.test_event"`) {
		t.Fatalf("test event: %d %s", resp.StatusCode, body)
	}
	_, body = h.do(http.MethodGet, statusPath, s, nil)
	if st := decode[status](t, body); st.EventCount != 1 || st.FirstEventAt == nil || st.FirstAppEventAt != nil {
		t.Fatalf("after test event: %s", body)
	}
	h.ingest(app.Key.Key, event())
	_, body = h.do(http.MethodGet, statusPath, s, nil)
	if st := decode[status](t, body); st.EventCount != 2 || st.FirstAppEventAt == nil || st.LastEventAt == nil {
		t.Fatalf("after app event: %s", body)
	}
	if v := h.verify(s, app.Environment.ID); !v.OK || v.Checked != 2 {
		t.Fatalf("verify: %+v", v)
	}
}

func TestDevSessionToken(t *testing.T) {
	h := newHarness(t)
	token := strings.Repeat("t", 40)
	ctx := context.Background()
	// Running twice (an API restart) keeps one dev user and one workspace.
	for i := 0; i < 2; i++ {
		if err := auth.EnsureDevSession(ctx, h.db.App, token); err != nil {
			t.Fatal(err)
		}
	}
	resp, body := h.do(http.MethodGet, "/v1/me", token, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"login":"dev"`) {
		t.Fatalf("me: %d %s", resp.StatusCode, body)
	}
	var users int
	if err := h.db.Super.QueryRow(ctx, "SELECT count(*) FROM users WHERE is_dev").Scan(&users); err != nil || users != 1 {
		t.Fatalf("dev users: %d %v", users, err)
	}
	h.createApp(token, "CHROMIQ")
}

func TestGitHubOAuthFlow(t *testing.T) {
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/oauth/access_token":
			_ = r.ParseForm()
			if r.Form.Get("code") != "good-code" || r.Form.Get("client_secret") != "secret" {
				http.Error(w, `{"error":"bad_verification_code"}`, http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"gho_test","token_type":"bearer","scope":"read:user"}`))
		case "/user":
			if r.Header.Get("Authorization") != "Bearer gho_test" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"id":4242,"login":"octo","name":"Octo Cat","avatar_url":"https://example.com/a.png"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer gh.Close()
	h := newHarness(t, func(c *config.Config) {
		c.GitHubClientID, c.GitHubClientSecret = "client", "secret"
		c.GitHubAuthURL = gh.URL + "/login/oauth/authorize"
		c.GitHubTokenURL = gh.URL + "/login/oauth/access_token"
		c.GitHubAPIURL = gh.URL
	})
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	resp, err := noRedirect.Get(h.srv.URL + "/auth/github/login")
	if err != nil {
		t.Fatal(err)
	}
	loc, _ := url.Parse(resp.Header.Get("Location"))
	state := loc.Query().Get("state")
	if resp.StatusCode != 302 || state == "" || loc.Query().Get("redirect_uri") != origin+"/auth/github/callback" {
		t.Fatalf("login redirect: %d %s", resp.StatusCode, loc)
	}
	var stateCookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == "catena_oauth_state" {
			stateCookie = c
		}
	}
	if stateCookie == nil || !stateCookie.HttpOnly {
		t.Fatal("state cookie missing or not HttpOnly")
	}

	callback := func(code, st string, withCookie bool) *http.Response {
		req, _ := http.NewRequest(http.MethodGet, h.srv.URL+"/auth/github/callback?code="+code+"&state="+st, nil)
		if withCookie {
			req.AddCookie(stateCookie)
		}
		resp, err := noRedirect.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	if r := callback("good-code", "wrong-state", true); r.StatusCode != 400 {
		t.Fatalf("bad state: %d", r.StatusCode)
	}
	if r := callback("good-code", state, false); r.StatusCode != 400 {
		t.Fatalf("missing state cookie: %d", r.StatusCode)
	}
	if r := callback("bad-code", state, true); r.StatusCode != 502 {
		t.Fatalf("bad code: %d", r.StatusCode)
	}
	r := callback("good-code", state, true)
	if r.StatusCode != 302 || r.Header.Get("Location") != origin+"/apps" {
		t.Fatalf("callback: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	var session *http.Cookie
	for _, c := range r.Cookies() {
		if c.Name == auth.SessionCookie {
			session = c
		}
	}
	if session == nil || !session.HttpOnly || session.SameSite != http.SameSiteLaxMode || session.Secure {
		t.Fatalf("session cookie: %+v", session)
	}
	resp2, body := h.do(http.MethodGet, "/v1/me", session.Value, nil)
	if resp2.StatusCode != 200 || !strings.Contains(string(body), `"login":"octo"`) || !strings.Contains(string(body), `"name":"octo"`) {
		t.Fatalf("me after oauth: %d %s", resp2.StatusCode, body)
	}
}

func TestOAuthNotConfiguredReturns503(t *testing.T) {
	h := newHarness(t)
	if resp, _ := h.do(http.MethodGet, "/auth/github/login", "", nil); resp.StatusCode != 503 {
		t.Fatalf("got %d", resp.StatusCode)
	}
}

func TestOpsEndpoints(t *testing.T) {
	h := newHarness(t)
	s := h.signIn(1, "ada")
	app := h.createApp(s, "CHROMIQ")
	h.ingest(app.Key.Key, event())
	for _, p := range []string{"/healthz", "/readyz"} {
		if resp, _ := h.do(http.MethodGet, p, "", nil); resp.StatusCode != 200 {
			t.Errorf("%s: %d", p, resp.StatusCode)
		}
	}
	_, body := h.do(http.MethodGet, "/metrics", "", nil)
	for _, m := range []string{
		`catena_events_ingested_total{environment="` + app.Environment.ID + `"} 1`,
		"catena_ingest_duration_seconds_bucket",
		"catena_rate_limited_total 0",
		"catena_chain_verify_failures_total 0",
	} {
		if !strings.Contains(string(body), m) {
			t.Errorf("metrics missing %q", m)
		}
	}
}
