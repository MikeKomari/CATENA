// Package ingest decodes and validates incoming audit events and appends the
// valid ones to the environment's chain.
package ingest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/gowebpki/jcs"

	"github.com/mikekomari/catena-audit/internal/chain"
	"github.com/mikekomari/catena-audit/internal/httpx"
)

// Limits from the event schema.
const (
	MaxEventsPerBatch = 100
	MaxEventBytes     = 32 * 1024
	MaxMetadataBytes  = 8 * 1024
	MaxBodyBytes      = 3*1024*1024 + 512*1024 // 3.5 MB: the largest valid batch always fits
	MaxFutureSkew     = 5 * time.Minute
	maxActionLen      = 100
)

var actionPattern = regexp.MustCompile(`^[a-z0-9_]+(\.[a-z0-9_]+)+$`)

// ErrEnvelope is returned for a malformed request body (HTTP 400).
type ErrEnvelope struct{ Msg string }

func (e ErrEnvelope) Error() string { return e.Msg }

// DecodeEnvelope parses {"events": [...]} strictly and returns each event's
// raw JSON, so every event can be validated on its own.
func DecodeEnvelope(body []byte) ([]json.RawMessage, error) {
	var env struct {
		Events *[]json.RawMessage `json:"events"`
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&env); err != nil {
		return nil, ErrEnvelope{"body must be a JSON object {\"events\": [...]}: " + cleanJSONErr(err)}
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, ErrEnvelope{"body must contain a single JSON object"}
	}
	if env.Events == nil {
		return nil, ErrEnvelope{"\"events\" is required"}
	}
	n := len(*env.Events)
	if n < 1 || n > MaxEventsPerBatch {
		return nil, ErrEnvelope{fmt.Sprintf("\"events\" must contain 1 to %d events, got %d", MaxEventsPerBatch, n)}
	}
	return *env.Events, nil
}

type wireActor struct {
	Type    *string `json:"type"`
	ID      *string `json:"id"`
	Display *string `json:"display"`
}

type wireTarget struct {
	Type    *string `json:"type"`
	ID      *string `json:"id"`
	Display *string `json:"display"`
}

type wireContext struct {
	IP        *string `json:"ip"`
	UserAgent *string `json:"user_agent"`
	RequestID *string `json:"request_id"`
}

type wireEvent struct {
	EventID    *string         `json:"event_id"`
	OccurredAt *string         `json:"occurred_at"`
	Actor      *wireActor      `json:"actor"`
	Action     *string         `json:"action"`
	Target     *wireTarget     `json:"target"`
	Outcome    *string         `json:"outcome"`
	Context    *wireContext    `json:"context"`
	Metadata   json.RawMessage `json:"metadata"`
}

// Validated is the outcome of validating one raw event.
type Validated struct {
	Input chain.Input
	// EventID is set whenever event_id parsed, even if other fields failed.
	EventID *uuid.UUID
	Errors  []httpx.FieldError
}

// OK reports whether the event passed validation.
func (v Validated) OK() bool { return len(v.Errors) == 0 }

type checker struct{ errs []httpx.FieldError }

func (c *checker) add(field, msg string) {
	c.errs = append(c.errs, httpx.FieldError{Field: field, Message: msg})
}

// str validates a string field. required=false allows nil (absent).
func (c *checker) str(field string, v *string, required bool, maxLen int) string {
	if v == nil {
		if required {
			c.add(field, "is required")
		}
		return ""
	}
	s := *v
	switch {
	case s == "":
		c.add(field, "must not be empty (omit optional fields instead)")
	case !utf8.ValidString(s):
		c.add(field, "must be valid UTF-8")
	case strings.ContainsRune(s, 0):
		c.add(field, "must not contain NUL characters")
	case utf8.RuneCountInString(s) > maxLen:
		c.add(field, fmt.Sprintf("must be at most %d characters", maxLen))
	}
	return s
}

// Validate decodes and validates one event against the strict schema and
// returns it normalized for hashing.
func Validate(raw json.RawMessage, now time.Time) Validated {
	var out Validated
	c := &checker{}
	if len(raw) > MaxEventBytes {
		c.add("", fmt.Sprintf("event must be at most %d bytes", MaxEventBytes))
		out.Errors = c.errs
		return out
	}
	if field, ok := findUnknownField(raw); ok {
		c.add(field, "is not a known field")
		out.Errors = c.errs
		return out
	}
	var w wireEvent
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&w); err != nil {
		c.add(jsonErrField(err), cleanJSONErr(err))
		out.Errors = c.errs
		return out
	}

	in := chain.Input{}
	if w.EventID == nil {
		c.add("/event_id", "is required")
	} else if id, err := uuid.Parse(*w.EventID); err != nil || len(*w.EventID) != 36 {
		c.add("/event_id", "must be a UUID in canonical 8-4-4-4-12 form")
	} else {
		in.EventID = id
		out.EventID = &id
	}

	if w.OccurredAt == nil {
		c.add("/occurred_at", "is required")
	} else if t, err := time.Parse(time.RFC3339Nano, *w.OccurredAt); err != nil {
		c.add("/occurred_at", "must be an RFC 3339 timestamp")
	} else if t.After(now.Add(MaxFutureSkew)) {
		c.add("/occurred_at", "must not be more than 5 minutes in the future")
	} else {
		in.OccurredAt = chain.NormalizeTime(t)
	}

	if w.Actor == nil {
		c.add("/actor", "is required")
	} else {
		in.Actor.Type = c.str("/actor/type", w.Actor.Type, true, 16)
		if w.Actor.Type != nil && *w.Actor.Type != "" {
			switch in.Actor.Type {
			case "user", "service", "agent":
			default:
				c.add("/actor/type", "must be one of user, service, agent")
			}
		}
		in.Actor.ID = c.str("/actor/id", w.Actor.ID, true, 256)
		in.Actor.Display = c.str("/actor/display", w.Actor.Display, false, 256)
	}

	in.Action = c.str("/action", w.Action, true, maxActionLen)
	if in.Action != "" && !actionPattern.MatchString(in.Action) {
		c.add("/action", "must look like noun.verb (lower case letters, digits, underscores, dot-separated)")
	}

	if w.Target == nil {
		c.add("/target", "is required")
	} else {
		in.Target.Type = c.str("/target/type", w.Target.Type, true, 100)
		in.Target.ID = c.str("/target/id", w.Target.ID, true, 256)
		in.Target.Display = c.str("/target/display", w.Target.Display, false, 256)
	}

	in.Outcome = c.str("/outcome", w.Outcome, true, 16)
	if in.Outcome != "" && in.Outcome != "success" && in.Outcome != "failure" {
		c.add("/outcome", "must be success or failure")
	}

	if w.Context != nil {
		ctx := chain.Context{
			IP:        c.str("/context/ip", w.Context.IP, false, 45),
			UserAgent: c.str("/context/user_agent", w.Context.UserAgent, false, 512),
			RequestID: c.str("/context/request_id", w.Context.RequestID, false, 128),
		}
		if ctx.IP != "" {
			if _, err := netip.ParseAddr(ctx.IP); err != nil {
				c.add("/context/ip", "must be an IPv4 or IPv6 address")
			}
		}
		if !ctx.IsZero() {
			in.Context = &ctx
		}
	}

	if len(w.Metadata) > 0 {
		md, err := normalizeMetadata(w.Metadata)
		if err != nil {
			c.add("/metadata", err.Error())
		} else {
			in.Metadata = md
		}
	}

	out.Errors = c.errs
	if out.OK() {
		out.Input = in
	}
	return out
}

// normalizeMetadata returns the JCS form of a JSON object, or nil for {}.
// Storing the canonical form means the database round trip (jsonb) cannot
// change what is hashed.
func normalizeMetadata(raw json.RawMessage) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, errors.New("must be a JSON object")
	}
	if err := checkJSON(trimmed); err != nil {
		return nil, err
	}
	canon, err := jcs.Transform(trimmed)
	if err != nil {
		return nil, errors.New("must be JSON that can be canonicalized (RFC 8785): " + err.Error())
	}
	if len(canon) > MaxMetadataBytes {
		return nil, fmt.Errorf("must be at most %d bytes", MaxMetadataBytes)
	}
	if string(canon) == "{}" {
		return nil, nil
	}
	return canon, nil
}

// checkJSON rejects duplicate object keys and NUL characters in strings,
// neither of which survives storage in PostgreSQL jsonb unchanged.
func checkJSON(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	type frame struct {
		obj    bool
		keys   map[string]bool
		expect bool // in an object, next string token is a key
	}
	var stack []*frame
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return errors.New("must be valid JSON")
		}
		var top *frame
		if len(stack) > 0 {
			top = stack[len(stack)-1]
		}
		isKey := top != nil && top.obj && top.expect
		switch v := tok.(type) {
		case json.Delim:
			switch v {
			case '{':
				stack = append(stack, &frame{obj: true, keys: map[string]bool{}, expect: true})
				continue
			case '[':
				stack = append(stack, &frame{})
				continue
			default:
				stack = stack[:len(stack)-1]
			}
		case string:
			if strings.ContainsRune(v, 0) {
				return errors.New("must not contain NUL characters")
			}
			if isKey {
				if top.keys[v] {
					return fmt.Errorf("has duplicate key %q", v)
				}
				top.keys[v] = true
				top.expect = false
				continue
			}
		}
		if len(stack) > 0 && stack[len(stack)-1].obj {
			stack[len(stack)-1].expect = true
		}
	}
}

var knownFields = map[string]map[string]bool{
	"":         {"event_id": true, "occurred_at": true, "actor": true, "action": true, "target": true, "outcome": true, "context": true, "metadata": true},
	"/actor":   {"type": true, "id": true, "display": true},
	"/target":  {"type": true, "id": true, "display": true},
	"/context": {"ip": true, "user_agent": true, "request_id": true},
}

// findUnknownField returns the JSON pointer of the first field that is not in
// the schema, so the error names the exact place (encoding/json only gives
// the bare key name).
func findUnknownField(raw []byte) (string, bool) {
	var top map[string]json.RawMessage
	if json.Unmarshal(raw, &top) != nil {
		return "", false // not an object; the typed decode reports it
	}
	for k := range top {
		if !knownFields[""][k] {
			return "/" + k, true
		}
	}
	for _, obj := range []string{"actor", "target", "context"} {
		var nested map[string]json.RawMessage
		if v, ok := top[obj]; !ok || json.Unmarshal(v, &nested) != nil {
			continue
		}
		for k := range nested {
			if !knownFields["/"+obj][k] {
				return "/" + obj + "/" + k, true
			}
		}
	}
	return "", false
}

var unknownField = regexp.MustCompile(`unknown field "([^"]+)"`)

func jsonErrField(err error) string {
	var te *json.UnmarshalTypeError
	if errors.As(err, &te) && te.Field != "" {
		return "/" + strings.ReplaceAll(te.Field, ".", "/")
	}
	if m := unknownField.FindStringSubmatch(err.Error()); m != nil {
		return "/" + m[1]
	}
	return ""
}

func cleanJSONErr(err error) string {
	var te *json.UnmarshalTypeError
	if errors.As(err, &te) {
		return fmt.Sprintf("has the wrong type (expected %s)", jsonTypeName(te.Type.Kind().String()))
	}
	if m := unknownField.FindStringSubmatch(err.Error()); m != nil {
		return "is not a known field"
	}
	return strings.TrimPrefix(err.Error(), "json: ")
}

func jsonTypeName(kind string) string {
	switch kind {
	case "ptr", "struct", "map":
		return "object"
	case "slice":
		return "array"
	default:
		return kind
	}
}
