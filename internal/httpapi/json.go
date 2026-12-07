package httpapi

import (
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/mikekomari/catena-audit/internal/chain"
	"github.com/mikekomari/catena-audit/internal/manage"
	"github.com/mikekomari/catena-audit/internal/platform/db/store"
	"github.com/mikekomari/catena-audit/internal/query"
)

// API representations (snake_case, matching api/openapi.yaml).

type appJSON struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Slug      string    `json:"slug"`
	IsSystem  bool      `json:"is_system"`
	CreatedAt string    `json:"created_at"`
}

type envJSON struct {
	ID        uuid.UUID `json:"id"`
	AppID     uuid.UUID `json:"app_id"`
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`
	CreatedAt string    `json:"created_at"`
}

type keyJSON struct {
	ID            uuid.UUID `json:"id"`
	EnvironmentID uuid.UUID `json:"environment_id"`
	Prefix        string    `json:"prefix"`
	Last4         string    `json:"last4"`
	CreatedBy     uuid.UUID `json:"created_by"`
	CreatedAt     string    `json:"created_at"`
	LastUsedAt    *string   `json:"last_used_at"`
	RevokedAt     *string   `json:"revoked_at"`
}

type createdKeyJSON struct {
	keyJSON
	Key    string `json:"key"`
	EnvVar string `json:"env_var"`
}

type eventJSON struct {
	EnvironmentID uuid.UUID       `json:"environment_id"`
	Seq           int64           `json:"seq"`
	EventID       uuid.UUID       `json:"event_id"`
	OccurredAt    string          `json:"occurred_at"`
	ReceivedAt    string          `json:"received_at"`
	Actor         chain.Actor     `json:"actor"`
	Action        string          `json:"action"`
	Target        chain.Target    `json:"target"`
	Outcome       string          `json:"outcome"`
	Context       *chain.Context  `json:"context,omitempty"`
	Metadata      json.RawMessage `json:"metadata,omitempty"`
	PrevHash      string          `json:"prev_hash"`
	Hash          string          `json:"hash"`
}

type listJSON[T any] struct {
	Data       []T     `json:"data"`
	NextCursor *string `json:"next_cursor"`
}

func ts(t time.Time) string { return chain.FormatTime(t) }

func tsPtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := ts(*t)
	return &s
}

func toApp(a store.App) appJSON {
	return appJSON{ID: a.ID, Name: a.Name, Slug: a.Slug, IsSystem: a.IsSystem, CreatedAt: ts(a.CreatedAt)}
}

func toEnv(e store.Environment) envJSON {
	return envJSON{ID: e.ID, AppID: e.AppID, Name: e.Name, Kind: e.Kind, CreatedAt: ts(e.CreatedAt)}
}

func toKey(k store.ApiKey) keyJSON {
	return keyJSON{
		ID: k.ID, EnvironmentID: k.EnvironmentID, Prefix: k.Prefix, Last4: k.Last4, CreatedBy: k.CreatedBy,
		CreatedAt: ts(k.CreatedAt), LastUsedAt: tsPtr(k.LastUsedAt), RevokedAt: tsPtr(k.RevokedAt),
	}
}

func toCreatedKey(k manage.CreatedKey) createdKeyJSON {
	return createdKeyJSON{keyJSON: toKey(k.ApiKey), Key: k.Plain, EnvVar: "CATENA_API_KEY"}
}

func toEvent(s chain.Stored) eventJSON {
	return eventJSON{
		EnvironmentID: s.EnvironmentID, Seq: s.Seq, EventID: s.EventID,
		OccurredAt: ts(s.OccurredAt), ReceivedAt: ts(s.ReceivedAt),
		Actor: s.Actor, Action: s.Action, Target: s.Target, Outcome: s.Outcome,
		Context: s.Context, Metadata: s.Metadata,
		PrevHash: hex.EncodeToString(s.PrevHash), Hash: hex.EncodeToString(s.Hash),
	}
}

func mapList[S, T any](p query.Page[S], f func(S) T) listJSON[T] {
	out := listJSON[T]{Data: make([]T, 0, len(p.Data)), NextCursor: p.NextCursor}
	for _, v := range p.Data {
		out.Data = append(out.Data, f(v))
	}
	return out
}
