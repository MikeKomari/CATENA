package ingest

import (
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mikekomari/catena-audit/internal/auth"
	"github.com/mikekomari/catena-audit/internal/chain"
	"github.com/mikekomari/catena-audit/internal/httpx"
	"github.com/mikekomari/catena-audit/internal/metrics"
	"github.com/mikekomari/catena-audit/internal/platform/db"
	"github.com/mikekomari/catena-audit/internal/platform/db/store"
)

// Result statuses beyond the chain's.
const StatusInvalid = "invalid"

// Result is one entry of the ingest response, in request order.
type Result struct {
	Index   int            `json:"index"`
	EventID string         `json:"event_id,omitempty"`
	Status  string         `json:"status"`
	Seq     int64          `json:"seq,omitempty"`
	Error   *httpx.Problem `json:"error,omitempty"`
}

// Summary counts results by status.
type Summary struct {
	Created   int `json:"created"`
	Duplicate int `json:"duplicate"`
	Conflict  int `json:"conflict"`
	Invalid   int `json:"invalid"`
}

// Response is the body of a 200 from POST /v1/events.
type Response struct {
	Results []Result `json:"results"`
	Summary Summary  `json:"summary"`
}

// Handler serves POST /v1/events. KeyAuth and RateLimit run before it.
type Handler struct {
	Pool    *pgxpool.Pool
	Metrics *metrics.Metrics
	Log     *slog.Logger
	Now     func() time.Time
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	defer func() { h.Metrics.IngestDuration.Observe(time.Since(start).Seconds()) }()
	key, _ := auth.Key(r.Context())

	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		h.reject("unsupported_media_type")
		httpx.Error(w, r, http.StatusUnsupportedMediaType, httpx.TypeMediaType, "Unsupported media type", "Send Content-Type: application/json.")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			h.reject("payload_too_large")
			httpx.Error(w, r, http.StatusRequestEntityTooLarge, httpx.TypeTooLarge, "Payload too large", "Request body must be at most 3.5 MB.")
			return
		}
		h.reject("bad_request")
		httpx.Error(w, r, http.StatusBadRequest, httpx.TypeBadRequest, "Bad request", "Could not read the request body.")
		return
	}
	raws, err := DecodeEnvelope(body)
	if err != nil {
		h.reject("bad_request")
		httpx.Error(w, r, http.StatusBadRequest, httpx.TypeBadRequest, "Bad request", err.Error())
		return
	}

	now := h.now()
	resp := Response{Results: make([]Result, len(raws))}
	var inputs []chain.Input
	var positions []int
	for i, raw := range raws {
		v := Validate(raw, now)
		resp.Results[i] = Result{Index: i}
		if v.EventID != nil {
			resp.Results[i].EventID = v.EventID.String()
		}
		if !v.OK() {
			p := httpx.NewProblem(http.StatusUnprocessableEntity, httpx.TypeValidation, "Invalid event", "")
			p.Errors = v.Errors
			resp.Results[i].Status, resp.Results[i].Error = StatusInvalid, &p
			resp.Summary.Invalid++
			h.reject("invalid")
			continue
		}
		inputs = append(inputs, v.Input)
		positions = append(positions, i)
	}

	if len(inputs) > 0 {
		var results []chain.Result
		err := db.InTx(r.Context(), h.Pool, func(tx pgx.Tx) error {
			var err error
			results, err = chain.Append(r.Context(), tx, key.EnvironmentID, inputs, now)
			return err
		})
		if err != nil {
			h.Log.ErrorContext(r.Context(), "append events", "err", err, "environment_id", key.EnvironmentID, "key_id", key.KeyID)
			httpx.Error(w, r, http.StatusServiceUnavailable, httpx.TypeUnavailable, "Service unavailable",
				"Nothing from this batch was stored. Retry later; resending is safe.")
			return
		}
		for j, res := range results {
			out := &resp.Results[positions[j]]
			out.Status, out.Seq = string(res.Status), res.Seq
			switch res.Status {
			case chain.Created:
				resp.Summary.Created++
			case chain.Duplicate:
				resp.Summary.Duplicate++
			case chain.Conflict:
				p := httpx.NewProblem(http.StatusConflict, httpx.TypeConflict, "Conflicting event",
					"An event with this event_id was already stored with a different body.")
				out.Error, out.Seq = &p, 0
				resp.Summary.Conflict++
				h.reject("conflict")
			}
		}
		if resp.Summary.Created > 0 {
			h.Metrics.EventsIngested.WithLabelValues(key.EnvironmentID.String()).Add(float64(resp.Summary.Created))
		}
	}

	if key.LastUsedAt == nil || now.Sub(*key.LastUsedAt) > time.Minute {
		if err := store.New(h.Pool).TouchAPIKey(r.Context(), key.KeyID); err != nil {
			h.Log.WarnContext(r.Context(), "touch api key", "err", err, "key_id", key.KeyID)
		}
	}
	h.Log.InfoContext(r.Context(), "ingest",
		"environment_id", key.EnvironmentID, "key_id", key.KeyID,
		"created", resp.Summary.Created, "duplicate", resp.Summary.Duplicate,
		"conflict", resp.Summary.Conflict, "invalid", resp.Summary.Invalid)
	httpx.WriteJSON(w, http.StatusOK, resp)
}

func (h *Handler) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

func (h *Handler) reject(reason string) { h.Metrics.EventsRejected.WithLabelValues(reason).Inc() }
