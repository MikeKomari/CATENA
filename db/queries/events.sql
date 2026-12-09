-- name: LockChainHead :one
SELECT seq, head_hash FROM chain_heads WHERE environment_id = $1 FOR UPDATE;

-- name: GetChainHead :one
SELECT seq, head_hash FROM chain_heads WHERE environment_id = $1;

-- name: UpdateChainHead :exec
UPDATE chain_heads SET seq = $2, head_hash = $3, updated_at = now() WHERE environment_id = $1;

-- name: FindEventsByIDs :many
SELECT event_id, seq, request_hash FROM events
WHERE environment_id = @environment_id AND event_id = ANY(@event_ids::uuid[]);

-- name: InsertEvent :exec
INSERT INTO events (
    environment_id, seq, event_id, occurred_at, received_at,
    actor_type, actor_id, actor_display, action,
    target_type, target_id, target_display, outcome,
    context, metadata, request_hash, prev_hash, hash
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18
);

-- name: ListEventsAfterSeq :many
SELECT * FROM events
WHERE environment_id = $1 AND seq > $2
ORDER BY seq
LIMIT $3;

-- name: ListEvents :many
SELECT * FROM events
WHERE environment_id = @environment_id
  AND (sqlc.narg(actor_id)::text IS NULL OR actor_id = sqlc.narg(actor_id))
  AND (sqlc.narg(action)::text IS NULL OR action = sqlc.narg(action))
  AND (sqlc.narg(target_type)::text IS NULL OR target_type = sqlc.narg(target_type))
  AND (sqlc.narg(target_id)::text IS NULL OR target_id = sqlc.narg(target_id))
  AND (sqlc.narg(outcome)::text IS NULL OR outcome = sqlc.narg(outcome))
  AND (sqlc.narg(occurred_from)::timestamptz IS NULL OR occurred_at >= sqlc.narg(occurred_from))
  AND (sqlc.narg(occurred_to)::timestamptz IS NULL OR occurred_at < sqlc.narg(occurred_to))
  AND (sqlc.narg(before_seq)::bigint IS NULL OR seq < sqlc.narg(before_seq))
ORDER BY seq DESC
LIMIT @lim;

-- name: GetEventByEventID :one
SELECT * FROM events WHERE environment_id = $1 AND event_id = $2;

-- name: ExportEvents :many
SELECT * FROM events
WHERE environment_id = @environment_id
  AND (sqlc.narg(actor_id)::text IS NULL OR actor_id = sqlc.narg(actor_id))
  AND (sqlc.narg(action)::text IS NULL OR action = sqlc.narg(action))
  AND (sqlc.narg(target_type)::text IS NULL OR target_type = sqlc.narg(target_type))
  AND (sqlc.narg(target_id)::text IS NULL OR target_id = sqlc.narg(target_id))
  AND (sqlc.narg(outcome)::text IS NULL OR outcome = sqlc.narg(outcome))
  AND (sqlc.narg(occurred_from)::timestamptz IS NULL OR occurred_at >= sqlc.narg(occurred_from))
  AND (sqlc.narg(occurred_to)::timestamptz IS NULL OR occurred_at < sqlc.narg(occurred_to))
  AND seq > @after_seq
ORDER BY seq
LIMIT @lim;

-- name: GetEventHashAtSeq :one
SELECT hash FROM events WHERE environment_id = $1 AND seq = $2;
