// Package httpx holds small HTTP helpers shared by handlers: JSON responses
// and RFC 9457 problem details.
package httpx

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5/middleware"
)

// FieldError points at one invalid field.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// Problem is an RFC 9457 problem details object.
type Problem struct {
	Type      string       `json:"type"`
	Title     string       `json:"title"`
	Status    int          `json:"status"`
	Detail    string       `json:"detail,omitempty"`
	RequestID string       `json:"request_id,omitempty"`
	Errors    []FieldError `json:"errors,omitempty"`
}

// Problem type URNs.
const (
	TypeBadRequest   = "urn:catena:problem:bad-request"
	TypeUnauthorized = "urn:catena:problem:unauthorized"
	TypeForbidden    = "urn:catena:problem:forbidden"
	TypeNotFound     = "urn:catena:problem:not-found"
	TypeConflict     = "urn:catena:problem:conflict"
	TypeValidation   = "urn:catena:problem:validation"
	TypeTooLarge     = "urn:catena:problem:payload-too-large"
	TypeMediaType    = "urn:catena:problem:unsupported-media-type"
	TypeRateLimited  = "urn:catena:problem:rate-limited"
	TypeInternal     = "urn:catena:problem:internal"
	TypeUnavailable  = "urn:catena:problem:unavailable"
	TypeBadGateway   = "urn:catena:problem:bad-gateway"
	TypeKeyLimit     = "urn:catena:problem:key-limit"
)

// NewProblem builds a Problem.
func NewProblem(status int, typ, title, detail string) Problem {
	return Problem{Type: typ, Title: title, Status: status, Detail: detail}
}

// WriteJSON writes v as JSON with status.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Debug("write response", "err", err)
	}
}

// WriteProblem writes p as application/problem+json, stamping the request id.
func WriteProblem(w http.ResponseWriter, r *http.Request, p Problem) {
	p.RequestID = middleware.GetReqID(r.Context())
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}

// Error writes a simple problem.
func Error(w http.ResponseWriter, r *http.Request, status int, typ, title, detail string) {
	WriteProblem(w, r, NewProblem(status, typ, title, detail))
}

// Internal logs err (never request bodies) and writes a 500.
func Internal(w http.ResponseWriter, r *http.Request, log *slog.Logger, err error) {
	log.ErrorContext(r.Context(), "internal error", "err", err, "request_id", middleware.GetReqID(r.Context()))
	Error(w, r, http.StatusInternalServerError, TypeInternal, "Internal server error", "")
}

// NotFound writes a 404 (also used for other workspaces' resources).
func NotFound(w http.ResponseWriter, r *http.Request) {
	Error(w, r, http.StatusNotFound, TypeNotFound, "Not found", "")
}
