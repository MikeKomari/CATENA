-- name: InsertApp :one
INSERT INTO apps (workspace_id, name, slug, is_system, created_by)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: GetApp :one
SELECT * FROM apps WHERE id = $1 AND workspace_id = $2;

-- name: ListApps :many
SELECT * FROM apps
WHERE workspace_id = @workspace_id
  AND (sqlc.narg(cursor_created_at)::timestamptz IS NULL
       OR (created_at, id) < (sqlc.narg(cursor_created_at)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY created_at DESC, id DESC
LIMIT @lim;

-- name: InsertEnvironment :one
INSERT INTO environments (app_id, name, kind) VALUES ($1, $2, $3) RETURNING *;

-- name: InsertChainHead :exec
INSERT INTO chain_heads (environment_id) VALUES ($1);

-- name: ListEnvironments :many
SELECT * FROM environments
WHERE app_id = @app_id
  AND (sqlc.narg(cursor_created_at)::timestamptz IS NULL
       OR (created_at, id) < (sqlc.narg(cursor_created_at)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY created_at DESC, id DESC
LIMIT @lim;

-- name: GetEnvironmentScoped :one
SELECT e.id, e.app_id, e.name, e.kind, e.created_at, a.is_system
FROM environments e JOIN apps a ON a.id = e.app_id
WHERE e.id = $1 AND a.workspace_id = $2;

-- name: LockEnvironmentScoped :one
SELECT e.id, e.kind, a.is_system
FROM environments e JOIN apps a ON a.id = e.app_id
WHERE e.id = $1 AND a.workspace_id = $2
FOR UPDATE OF e;

-- name: GetSystemEnvironment :one
SELECT e.id
FROM environments e JOIN apps a ON a.id = e.app_id
WHERE a.workspace_id = $1 AND a.is_system AND e.name = 'prod';
