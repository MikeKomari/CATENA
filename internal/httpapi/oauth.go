package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/oauth2"

	"github.com/mikekomari/catena-audit/internal/account"
	"github.com/mikekomari/catena-audit/internal/auth"
	"github.com/mikekomari/catena-audit/internal/config"
	"github.com/mikekomari/catena-audit/internal/httpx"
	"github.com/mikekomari/catena-audit/internal/platform/db/store"
)

const stateCookie = "catena_oauth_state"

// OAuth implements GitHub sign-in (ADR 0007).
type OAuth struct {
	cfg    config.Config
	oauth  *oauth2.Config
	pool   *pgxpool.Pool
	log    *slog.Logger
	client *http.Client
}

// NewOAuth configures GitHub OAuth from cfg. When GitHub is not configured,
// the endpoints answer 503.
func NewOAuth(cfg config.Config, pool *pgxpool.Pool, log *slog.Logger) *OAuth {
	return &OAuth{
		cfg: cfg, pool: pool, log: log,
		client: &http.Client{Timeout: 10 * time.Second},
		oauth: &oauth2.Config{
			ClientID:     cfg.GitHubClientID,
			ClientSecret: cfg.GitHubClientSecret,
			Endpoint:     oauth2.Endpoint{AuthURL: cfg.GitHubAuthURL, TokenURL: cfg.GitHubTokenURL, AuthStyle: oauth2.AuthStyleInParams},
			RedirectURL:  cfg.PublicWebOrigin + "/auth/github/callback",
			Scopes:       []string{"read:user"},
		},
	}
}

func (o *OAuth) notConfigured(w http.ResponseWriter, r *http.Request) bool {
	if o.cfg.OAuthEnabled() {
		return false
	}
	httpx.Error(w, r, http.StatusServiceUnavailable, httpx.TypeUnavailable, "GitHub sign-in is not configured",
		"Set GITHUB_CLIENT_ID and GITHUB_CLIENT_SECRET, or use DEV_SESSION_TOKEN for local development.")
	return true
}

// Login redirects to GitHub with a random state stored in a short-lived cookie.
func (o *OAuth) Login(w http.ResponseWriter, r *http.Request) {
	if o.notConfigured(w, r) {
		return
	}
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		httpx.Internal(w, r, o.log, err)
		return
	}
	state := base64.RawURLEncoding.EncodeToString(b[:])
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure is off only for http://localhost (ADR 0007)
		Name: stateCookie, Value: state, Path: "/auth/github", MaxAge: 600,
		HttpOnly: true, Secure: o.cfg.SecureCookies(), SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, o.oauth.AuthCodeURL(state), http.StatusFound)
}

type githubUser struct {
	ID        int64  `json:"id"`
	Login     string `json:"login"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatar_url"`
}

// Callback checks state, exchanges the code, provisions the user and starts a session.
func (o *OAuth) Callback(w http.ResponseWriter, r *http.Request) {
	if o.notConfigured(w, r) {
		return
	}
	c, err := r.Cookie(stateCookie)
	state := r.URL.Query().Get("state")
	code := r.URL.Query().Get("code")
	http.SetCookie(w, &http.Cookie{Name: stateCookie, Value: "", Path: "/auth/github", MaxAge: -1, HttpOnly: true, Secure: o.cfg.SecureCookies(), SameSite: http.SameSiteLaxMode}) //nolint:gosec // Secure is off only for http://localhost (ADR 0007)
	if err != nil || state == "" || code == "" || len(code) > 512 ||
		subtle.ConstantTimeCompare([]byte(c.Value), []byte(state)) != 1 {
		httpx.Error(w, r, http.StatusBadRequest, httpx.TypeBadRequest, "Sign-in failed", "The sign-in request expired or was tampered with. Start again.")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	ctx = context.WithValue(ctx, oauth2.HTTPClient, o.client)
	tok, err := o.oauth.Exchange(ctx, code)
	if err != nil {
		o.log.WarnContext(r.Context(), "github code exchange failed", "err", err)
		httpx.Error(w, r, http.StatusBadGateway, httpx.TypeBadGateway, "GitHub sign-in failed", "")
		return
	}
	gu, err := o.fetchUser(ctx, tok)
	if err != nil {
		o.log.WarnContext(r.Context(), "github user lookup failed", "err", err)
		httpx.Error(w, r, http.StatusBadGateway, httpx.TypeBadGateway, "GitHub sign-in failed", "")
		return
	}

	plain, hash, err := auth.NewSessionToken()
	if err != nil {
		httpx.Internal(w, r, o.log, err)
		return
	}
	if _, err := auth.SignIn(r.Context(), o.pool, account.Identity{
		GitHubID: &gu.ID, Login: gu.Login, Name: gu.Name, AvatarURL: gu.AvatarURL,
	}, hash, "github"); err != nil {
		httpx.Internal(w, r, o.log, err)
		return
	}
	auth.SetSessionCookie(w, plain, o.cfg.SecureCookies())
	http.Redirect(w, r, o.cfg.PublicWebOrigin+"/apps", http.StatusFound)
}

func (o *OAuth) fetchUser(ctx context.Context, tok *oauth2.Token) (githubUser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.cfg.GitHubAPIURL+"/user", nil)
	if err != nil {
		return githubUser{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	tok.SetAuthHeader(req)
	resp, err := o.client.Do(req)
	if err != nil {
		return githubUser{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return githubUser{}, fmt.Errorf("github /user returned %d", resp.StatusCode)
	}
	var gu githubUser
	if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 1<<20)).Decode(&gu); err != nil {
		return githubUser{}, err
	}
	if gu.ID == 0 || gu.Login == "" {
		return githubUser{}, fmt.Errorf("github /user returned no id or login")
	}
	return gu, nil
}

func (s *Server) queries() *store.Queries { return store.New(s.Pool) }
