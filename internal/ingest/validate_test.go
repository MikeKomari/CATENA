package ingest

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

const validEvent = `{
  "event_id": "01938f5e-7a1c-7b2e-9c4d-2f6a8b0c1d3e",
  "occurred_at": "2026-12-07T11:59:00.1234567+02:00",
  "actor": {"type": "user", "id": "user_42", "display": "Ada"},
  "action": "user.login",
  "target": {"type": "session", "id": "s1"},
  "outcome": "success",
  "context": {"ip": "2001:db8::1", "user_agent": "UA", "request_id": "r1"},
  "metadata": {"b": 1, "a": "x"}
}`

func mutate(t *testing.T, f func(m map[string]any)) json.RawMessage {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(validEvent), &m); err != nil {
		t.Fatal(err)
	}
	f(m)
	b, _ := json.Marshal(m)
	return b
}

func TestValidEventNormalized(t *testing.T) {
	v := Validate(json.RawMessage(validEvent), now)
	if !v.OK() {
		t.Fatalf("unexpected errors: %+v", v.Errors)
	}
	if got := v.Input.OccurredAt.Format(time.RFC3339Nano); got != "2026-12-07T09:59:00.123456Z" {
		t.Errorf("occurred_at not normalized: %s", got)
	}
	if string(v.Input.Metadata) != `{"a":"x","b":1}` {
		t.Errorf("metadata not canonical: %s", v.Input.Metadata)
	}
}

func TestValidationErrors(t *testing.T) {
	cases := []struct {
		name  string
		event json.RawMessage
		field string
	}{
		{"unknown field", mutate(t, func(m map[string]any) { m["tenant_id"] = "x" }), "/tenant_id"},
		{"unknown nested field", mutate(t, func(m map[string]any) { m["actor"].(map[string]any)["role"] = "admin" }), "/actor/role"},
		{"missing event_id", mutate(t, func(m map[string]any) { delete(m, "event_id") }), "/event_id"},
		{"bad uuid", mutate(t, func(m map[string]any) { m["event_id"] = "not-a-uuid" }), "/event_id"},
		{"braced uuid", mutate(t, func(m map[string]any) { m["event_id"] = "{01938f5e-7a1c-7b2e-9c4d-2f6a8b0c1d3e}" }), "/event_id"},
		{"bad time", mutate(t, func(m map[string]any) { m["occurred_at"] = "yesterday" }), "/occurred_at"},
		{"future time", mutate(t, func(m map[string]any) { m["occurred_at"] = "2026-12-07T12:05:01Z" }), "/occurred_at"},
		{"actor type", mutate(t, func(m map[string]any) { m["actor"].(map[string]any)["type"] = "robot" }), "/actor/type"},
		{"missing actor id", mutate(t, func(m map[string]any) { delete(m["actor"].(map[string]any), "id") }), "/actor/id"},
		{"empty display", mutate(t, func(m map[string]any) { m["actor"].(map[string]any)["display"] = "" }), "/actor/display"},
		{"action shape", mutate(t, func(m map[string]any) { m["action"] = "Login" }), "/action"},
		{"action single word", mutate(t, func(m map[string]any) { m["action"] = "login" }), "/action"},
		{"action too long", mutate(t, func(m map[string]any) { m["action"] = "a." + strings.Repeat("b", 99) }), "/action"},
		{"missing target", mutate(t, func(m map[string]any) { delete(m, "target") }), "/target"},
		{"outcome", mutate(t, func(m map[string]any) { m["outcome"] = "maybe" }), "/outcome"},
		{"ip", mutate(t, func(m map[string]any) { m["context"].(map[string]any)["ip"] = "999.1.1.1" }), "/context/ip"},
		{"metadata array", mutate(t, func(m map[string]any) { m["metadata"] = []any{1} }), "/metadata"},
		{"metadata too big", mutate(t, func(m map[string]any) { m["metadata"] = map[string]any{"x": strings.Repeat("y", 8200)} }), "/metadata"},
		{"metadata null", mutate(t, func(m map[string]any) { m["metadata"] = nil }), "/metadata"},
		{"wrong type", mutate(t, func(m map[string]any) { m["actor"] = "user_42" }), "/actor"},
		{"nul in string", mutate(t, func(m map[string]any) { m["target"].(map[string]any)["id"] = "a\x00b" }), "/target/id"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := Validate(tc.event, now)
			if v.OK() {
				t.Fatal("expected validation error")
			}
			found := false
			for _, e := range v.Errors {
				if e.Field == tc.field {
					found = true
				}
			}
			if !found {
				t.Fatalf("no error for %s: %+v", tc.field, v.Errors)
			}
		})
	}
}

func TestMetadataRawEdgeCases(t *testing.T) {
	base := strings.Replace(validEvent, `"metadata": {"b": 1, "a": "x"}`, `"metadata": %s`, 1)
	bad := map[string]string{
		"duplicate key": `{"a":1,"a":2}`,
		"nested dup":    `{"a":{"k":1,"k":2}}`,
		"nul escape":    `{"a":"x\u0000y"}`,
	}
	for name, md := range bad {
		v := Validate(json.RawMessage(fmt.Sprintf(base, md)), now)
		if v.OK() {
			t.Errorf("%s: expected error", name)
		}
	}
	ok := map[string]string{
		"same key in sibling objects": `{"a":{"k":1},"b":{"k":2}}`,
		"keys inside arrays":          `{"a":[{"k":1},{"k":2}]}`,
		"empty object becomes absent": `{}`,
	}
	for name, md := range ok {
		v := Validate(json.RawMessage(fmt.Sprintf(base, md)), now)
		if !v.OK() {
			t.Errorf("%s: unexpected %+v", name, v.Errors)
		}
	}
	if v := Validate(json.RawMessage(fmt.Sprintf(base, `{}`)), now); v.Input.Metadata != nil {
		t.Error("empty metadata should be nil")
	}
}

// RFC 8785 section 3.2.2 example.
func TestMetadataRFC8785Example(t *testing.T) {
	in := esc(`{"numbers":[333333333.33333329,1E30,4.50,2e-3,0.000000000000000000000000001],"string":"%u20ac$%u000F%u000aA'%u0042%u0022%u005c\\\"\/","literals":[null,true,false]}`)
	want := `{"literals":[null,true,false],"numbers":[333333333.3333333,1e+30,4.5,0.002,1e-27],"string":"€$\u000f\nA'B\"\\\\\"/"}`
	got, err := normalizeMetadata(json.RawMessage(in))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("\n got: %s\nwant: %s", got, want)
	}
}

// esc turns %uXXXX into JSON \uXXXX escapes, so this source file contains
// no escape sequences that editors or tools might rewrite.
func esc(s string) string { return strings.ReplaceAll(s, "%u", "\\u") }

func TestEventSizeLimit(t *testing.T) {
	big := mutate(t, func(m map[string]any) { m["target"].(map[string]any)["display"] = strings.Repeat("x", MaxEventBytes) })
	if v := Validate(big, now); v.OK() || v.Errors[0].Field != "" {
		t.Fatalf("expected size error: %+v", v.Errors)
	}
}

func TestDecodeEnvelope(t *testing.T) {
	bad := map[string]string{
		"not json":       `nope`,
		"missing events": `{}`,
		"empty":          `{"events":[]}`,
		"unknown field":  `{"events":[{}],"environment_id":"x"}`,
		"trailing data":  `{"events":[{}]} {}`,
		"too many":       `{"events":[` + strings.TrimSuffix(strings.Repeat(`{},`, 101), ",") + `]}`,
	}
	for name, body := range bad {
		if _, err := DecodeEnvelope([]byte(body)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	evs, err := DecodeEnvelope([]byte(`{"events":[{"a":1},{"b":2}]}`))
	if err != nil || len(evs) != 2 {
		t.Fatalf("got %d, %v", len(evs), err)
	}
}

func TestEventIDReportedEvenWhenInvalid(t *testing.T) {
	v := Validate(mutate(t, func(m map[string]any) { m["outcome"] = "maybe" }), now)
	if v.EventID == nil {
		t.Fatal("event id should be reported")
	}
}
