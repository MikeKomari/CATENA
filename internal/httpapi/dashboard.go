package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/mikekomari/catena-audit/internal/auth"
	"github.com/mikekomari/catena-audit/internal/httpx"
	"github.com/mikekomari/catena-audit/internal/manage"
	"github.com/mikekomari/catena-audit/internal/query"
)

const maxDashboardBody = 64 * 1024

func principal(r *http.Request) auth.UserPrincipal {
	p, _ := auth.User(r.Context())
	return p
}

// pathUUID parses a path parameter; malformed ids are "not found".
func pathUUID(w http.ResponseWriter, r *http.Request, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, name))
	if err != nil {
		httpx.NotFound(w, r)
		return uuid.Nil, false
	}
	return id, true
}

// decodeBody strictly decodes an optional JSON body (empty body = zero value).
func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxDashboardBody))
	if err != nil {
		httpx.Error(w, r, http.StatusRequestEntityTooLarge, httpx.TypeTooLarge, "Payload too large", "")
		return false
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return true
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, httpx.TypeBadRequest, "Bad request", "Invalid JSON body: "+err.Error())
		return false
	}
	return true
}

func pageParams(w http.ResponseWriter, r *http.Request) (string, int, bool) {
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 200 {
			httpx.Error(w, r, http.StatusBadRequest, httpx.TypeBadRequest, "Bad request", "limit must be between 1 and 200")
			return "", 0, false
		}
		limit = n
	}
	return r.URL.Query().Get("cursor"), limit, true
}

// writeErr maps service errors to problem responses.
func (s *Server) writeErr(w http.ResponseWriter, r *http.Request, err error) {
	var inv manage.InvalidError
	var conflict manage.ConflictError
	switch {
	case errors.Is(err, manage.ErrNotFound), errors.Is(err, query.ErrNotFound):
		httpx.NotFound(w, r)
	case errors.Is(err, query.ErrBadCursor):
		httpx.Error(w, r, http.StatusBadRequest, httpx.TypeBadRequest, "Bad request", "cursor is invalid")
	case errors.Is(err, manage.ErrKeyLimit):
		httpx.Error(w, r, http.StatusConflict, httpx.TypeKeyLimit, "Key limit reached", err.Error())
	case errors.As(err, &conflict):
		httpx.Error(w, r, http.StatusConflict, httpx.TypeConflict, "Conflict", conflict.Msg)
	case errors.As(err, &inv):
		p := httpx.NewProblem(http.StatusUnprocessableEntity, httpx.TypeValidation, "Invalid input", "")
		p.Errors = inv.Errors
		httpx.WriteProblem(w, r, p)
	default:
		httpx.Internal(w, r, s.Log, err)
	}
}

func (s *Server) getMe(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"user":      map[string]any{"id": p.UserID, "login": p.Login, "name": p.Name, "avatar_url": p.AvatarURL},
		"workspace": map[string]any{"id": p.WorkspaceID, "name": p.WorkspaceName, "role": p.Role},
	})
}

type envBody struct {
	Name *string `json:"name"`
	Kind *string `json:"kind"`
}

func (s *Server) createApp(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name        *string  `json:"name"`
		Slug        *string  `json:"slug"`
		Environment *envBody `json:"environment"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	in := manage.AppInput{Slug: body.Slug}
	if body.Name != nil {
		in.Name = *body.Name
	}
	if body.Environment != nil {
		in.Environment = manage.EnvironmentInput{Name: body.Environment.Name, Kind: body.Environment.Kind}
	}
	app, env, key, err := s.Manage.CreateApp(r.Context(), principal(r), in)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.Header().Set("Location", "/v1/apps/"+app.ID.String())
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"app": toApp(app), "environment": toEnv(env), "key": toCreatedKey(key)})
}

func (s *Server) listApps(w http.ResponseWriter, r *http.Request) {
	cursor, limit, ok := pageParams(w, r)
	if !ok {
		return
	}
	p, err := s.Query.ListApps(r.Context(), principal(r).WorkspaceID, cursor, limit)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, mapList(p, toApp))
}

func (s *Server) getApp(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r, "app_id")
	if !ok {
		return
	}
	a, err := s.Query.GetApp(r.Context(), principal(r).WorkspaceID, id)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toApp(a))
}

func (s *Server) createEnvironment(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r, "app_id")
	if !ok {
		return
	}
	var body envBody
	if !decodeBody(w, r, &body) {
		return
	}
	env, err := s.Manage.CreateEnvironment(r.Context(), principal(r), id, manage.EnvironmentInput{Name: body.Name, Kind: body.Kind})
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.Header().Set("Location", "/v1/apps/"+id.String()+"/environments")
	httpx.WriteJSON(w, http.StatusCreated, toEnv(env))
}

func (s *Server) listEnvironments(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r, "app_id")
	if !ok {
		return
	}
	cursor, limit, ok := pageParams(w, r)
	if !ok {
		return
	}
	p, err := s.Query.ListEnvironments(r.Context(), principal(r).WorkspaceID, id, cursor, limit)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, mapList(p, toEnv))
}

func (s *Server) createKey(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r, "env_id")
	if !ok {
		return
	}
	k, err := s.Manage.CreateKey(r.Context(), principal(r), id)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.Header().Set("Location", "/v1/environments/"+id.String()+"/keys")
	httpx.WriteJSON(w, http.StatusCreated, toCreatedKey(k))
}

func (s *Server) listKeys(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r, "env_id")
	if !ok {
		return
	}
	cursor, limit, ok := pageParams(w, r)
	if !ok {
		return
	}
	p, err := s.Query.ListKeys(r.Context(), principal(r).WorkspaceID, id, cursor, limit)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, mapList(p, toKey))
}

func (s *Server) revokeKey(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r, "key_id")
	if !ok {
		return
	}
	k, err := s.Manage.RevokeKey(r.Context(), principal(r), id)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toKey(k))
}

func (s *Server) sendTestEvent(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r, "env_id")
	if !ok {
		return
	}
	ev, err := s.Manage.SendTestEvent(r.Context(), principal(r), id)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, toEvent(ev))
}

func (s *Server) getStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r, "env_id")
	if !ok {
		return
	}
	st, err := s.Query.EnvironmentStatus(r.Context(), principal(r).WorkspaceID, id)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"environment_id":     id,
		"event_count":        st.EventCount,
		"first_event_at":     tsPtr(st.FirstEventAt),
		"first_app_event_at": tsPtr(st.FirstAppEventAt),
		"last_event_at":      tsPtr(st.LastEventAt),
	})
}

func (s *Server) listEvents(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r, "env_id")
	if !ok {
		return
	}
	cursor, limit, ok := pageParams(w, r)
	if !ok {
		return
	}
	f, ok := eventFilter(w, r)
	if !ok {
		return
	}
	p, err := s.Query.ListEvents(r.Context(), principal(r).WorkspaceID, id, f, cursor, limit)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, mapList(p, toEvent))
}

// eventFilter reads the event search filters shared by list and export.
func eventFilter(w http.ResponseWriter, r *http.Request) (query.EventFilter, bool) {
	q := r.URL.Query()
	opt := func(k string) *string {
		if v := q.Get(k); v != "" {
			return &v
		}
		return nil
	}
	f := query.EventFilter{
		ActorID: opt("actor_id"), Action: opt("action"), TargetType: opt("target_type"),
		TargetID: opt("target_id"), Outcome: opt("outcome"),
	}
	if f.Outcome != nil && *f.Outcome != "success" && *f.Outcome != "failure" {
		httpx.Error(w, r, http.StatusBadRequest, httpx.TypeBadRequest, "Bad request", "outcome must be success or failure")
		return f, false
	}
	for name, dst := range map[string]**time.Time{"from": &f.From, "to": &f.To} {
		if v := q.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339Nano, v)
			if err != nil {
				httpx.Error(w, r, http.StatusBadRequest, httpx.TypeBadRequest, "Bad request", name+" must be an RFC 3339 timestamp")
				return f, false
			}
			*dst = &t
		}
	}
	return f, true
}

func (s *Server) getEvent(w http.ResponseWriter, r *http.Request) {
	envID, ok := pathUUID(w, r, "env_id")
	if !ok {
		return
	}
	eventID, ok := pathUUID(w, r, "event_id")
	if !ok {
		return
	}
	ev, err := s.Query.GetEvent(r.Context(), principal(r).WorkspaceID, envID, eventID)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toEvent(ev))
}

func (s *Server) verifyChain(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r, "env_id")
	if !ok {
		return
	}
	res, err := s.Query.Verify(r.Context(), principal(r).WorkspaceID, id)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	out := map[string]any{"ok": res.OK, "checked": res.Checked, "head_seq": res.HeadSeq, "head_hash": res.HeadHash}
	if !res.OK {
		out["broken_seq"], out["reason"] = res.BrokenSeq, res.Reason
		s.Log.WarnContext(r.Context(), "chain verification failed", "environment_id", id, "broken_seq", res.BrokenSeq, "reason", res.Reason)
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(auth.SessionCookie); err == nil && c.Value != "" {
		if err := s.queries().DeleteSession(r.Context(), auth.HashToken(c.Value)); err != nil {
			httpx.Internal(w, r, s.Log, err)
			return
		}
	}
	auth.ClearSessionCookie(w, s.Config.SecureCookies())
	w.WriteHeader(http.StatusNoContent)
}
