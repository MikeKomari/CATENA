-- name: InsertAPIKey :one
INSERT INTO api_keys (environment_id, key_hash, prefix, last4, created_by)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: CountActiveKeys :one
SELECT count(*) FROM api_keys WHERE environment_id = $1 AND revoked_at IS NULL;

-- name: ListAPIKeys :many
SELECT * FROM api_keys
WHERE environment_id = @environment_id
  AND (sqlc.narg(cursor_created_at)::timestamptz IS NULL
       OR (created_at, id) < (sqlc.narg(cursor_created_at)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY created_at DESC, id DESC
LIMIT @lim;

-- name: LockAPIKeyScoped :one
SELECT k.*
FROM api_keys k
JOIN environments e ON e.id = k.environment_id
JOIN apps a ON a.id = e.app_id
WHERE k.id = $1 AND a.workspace_id = $2
FOR UPDATE OF k;

-- name: RevokeAPIKey :one
UPDATE api_keys SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL RETURNING *;

-- name: GetActiveKeyByHash :one
SELECT k.id, k.environment_id, k.last_used_at, e.app_id, a.workspace_id
FROM api_keys k
JOIN environments e ON e.id = k.environment_id
JOIN apps a ON a.id = e.app_id
WHERE k.key_hash = $1 AND k.revoked_at IS NULL;

-- name: TouchAPIKey :exec
UPDATE api_keys SET last_used_at = now()
WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute');
