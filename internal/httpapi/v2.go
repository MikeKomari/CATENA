package httpapi

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mikekomari/catena-audit/internal/checkpoint"
	"github.com/mikekomari/catena-audit/internal/export"
	"github.com/mikekomari/catena-audit/internal/httpx"
)

// exportWindow is how long each page of an export may take to write. It is
// renewed after every page, so a large export is not cut off by the server's
// 60 s WriteTimeout while a stalled client still is.
const exportWindow = 60 * time.Second

func (s *Server) exportEvents(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r, "env_id")
	if !ok {
		return
	}
	format := export.Format(r.URL.Query().Get("format"))
	if format != export.NDJSON && format != export.CSV {
		httpx.Error(w, r, http.StatusBadRequest, httpx.TypeBadRequest, "Bad request", "format must be ndjson or csv")
		return
	}
	f, ok := eventFilter(w, r)
	if !ok {
		return
	}
	if format == export.NDJSON && (f.ActorID != nil || f.Action != nil || f.TargetType != nil ||
		f.TargetID != nil || f.Outcome != nil || f.From != nil || f.To != nil) {
		httpx.Error(w, r, http.StatusBadRequest, httpx.TypeBadRequest, "Bad request",
			"ndjson exports are always complete so they can be verified; use format=csv to filter")
		return
	}
	env, err := s.Query.Environment(r.Context(), principal(r).WorkspaceID, id)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}

	ext, ctype := "ndjson", "application/x-ndjson"
	if format == export.CSV {
		ext, ctype = "csv", "text/csv; charset=utf-8"
	}
	name := fmt.Sprintf("catena-%s-%s.%s", safeName(env.Name), id.String()[:8], ext)
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(exportWindow))
	err = export.Stream(r.Context(), s.Pool, id, f, format, w, func() error {
		if err := rc.Flush(); err != nil {
			return err
		}
		return rc.SetWriteDeadline(time.Now().Add(exportWindow))
	})
	if err != nil {
		// Headers are already sent; the truncated file is the client's signal,
		// and an NDJSON file cut short still fails catena-verify's head check.
		s.Log.ErrorContext(r.Context(), "export failed", "environment_id", id, "err", err)
	}
}

// safeName keeps a file name to letters, digits, dash and underscore.
func safeName(v string) string {
	return strings.Map(func(c rune) rune {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' {
			return c
		}
		return '-'
	}, v)
}

func (s *Server) checkpointsOff(w http.ResponseWriter, r *http.Request) {
	httpx.Error(w, r, http.StatusServiceUnavailable, httpx.TypeUnavailable, "Checkpoints are not configured",
		"set CHECKPOINT_SIGNING_KEY to turn on signed checkpoints")
}

func (s *Server) getCheckpointKey(w http.ResponseWriter, r *http.Request) {
	if s.Checkpoints.Signer == nil {
		s.checkpointsOff(w, r)
		return
	}
	sg := s.Checkpoints.Signer
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"algorithm":  "ed25519",
		"key_id":     sg.KeyID(),
		"public_key": base64.StdEncoding.EncodeToString(sg.PublicKey()),
		"publishing": s.Checkpoints.Publisher != nil,
	})
}

func (s *Server) createCheckpoint(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r, "env_id")
	if !ok {
		return
	}
	if _, err := s.Query.Environment(r.Context(), principal(r).WorkspaceID, id); err != nil {
		s.writeErr(w, r, err)
		return
	}
	cp, created, err := s.Checkpoints.Create(r.Context(), id)
	var broken *checkpoint.BrokenError
	switch {
	case errors.Is(err, checkpoint.ErrDisabled):
		s.checkpointsOff(w, r)
	case errors.Is(err, checkpoint.ErrEmptyChain):
		httpx.Error(w, r, http.StatusConflict, httpx.TypeConflict, "Nothing to checkpoint", "the chain has no events yet")
	case errors.As(err, &broken):
		s.Log.WarnContext(r.Context(), "chain verification failed; checkpoint not signed",
			"environment_id", id, "broken_seq", broken.Seq, "reason", broken.Reason)
		httpx.Error(w, r, http.StatusConflict, httpx.TypeConflict, "Chain verification failed",
			fmt.Sprintf("seq %d failed (%s); a broken chain is never signed", broken.Seq, broken.Reason))
	case err != nil:
		httpx.Internal(w, r, s.Log, err)
	case created:
		httpx.WriteJSON(w, http.StatusCreated, cp)
	default:
		httpx.WriteJSON(w, http.StatusOK, cp)
	}
}

func (s *Server) listCheckpoints(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r, "env_id")
	if !ok {
		return
	}
	cursor, limit, ok := pageParams(w, r)
	if !ok {
		return
	}
	var before int64
	if cursor != "" {
		b, err := base64.RawURLEncoding.DecodeString(cursor)
		n, perr := strconv.ParseInt(strings.TrimPrefix(string(b), "cp:"), 10, 64)
		if err != nil || perr != nil || !strings.HasPrefix(string(b), "cp:") || n < 1 {
			httpx.Error(w, r, http.StatusBadRequest, httpx.TypeBadRequest, "Bad request", "cursor is invalid")
			return
		}
		before = n
	}
	if _, err := s.Query.Environment(r.Context(), principal(r).WorkspaceID, id); err != nil {
		s.writeErr(w, r, err)
		return
	}
	rows, err := s.Checkpoints.List(r.Context(), id, before, limit+1)
	if err != nil {
		httpx.Internal(w, r, s.Log, err)
		return
	}
	out := listJSON[checkpoint.Checkpoint]{Data: rows}
	if len(rows) > limit {
		out.Data = rows[:limit]
		c := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("cp:%d", rows[limit-1].Seq)))
		out.NextCursor = &c
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
