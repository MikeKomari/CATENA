-- name: GetUserByGitHubID :one
SELECT * FROM users WHERE github_id = $1;

-- name: GetDevUser :one
SELECT * FROM users WHERE is_dev;

-- name: InsertUser :one
INSERT INTO users (github_id, is_dev, login, name, avatar_url)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: UpdateUserProfile :exec
UPDATE users SET login = $2, name = $3, avatar_url = $4 WHERE id = $1;

-- name: InsertWorkspace :one
INSERT INTO workspaces (name) VALUES ($1) RETURNING *;

-- name: InsertMember :exec
INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, $3);

-- name: GetMembershipByUser :one
SELECT w.id AS workspace_id, w.name AS workspace_name, m.role
FROM workspace_members m JOIN workspaces w ON w.id = m.workspace_id
WHERE m.user_id = $1;

-- name: UpsertSession :exec
INSERT INTO sessions (token_hash, user_id, expires_at)
VALUES ($1, $2, $3)
ON CONFLICT (token_hash) DO UPDATE SET user_id = EXCLUDED.user_id, expires_at = EXCLUDED.expires_at;

-- name: GetSessionPrincipal :one
SELECT u.id AS user_id, u.login, u.name, u.avatar_url,
       w.id AS workspace_id, w.name AS workspace_name, m.role, s.last_seen_at
FROM sessions s
JOIN users u ON u.id = s.user_id
JOIN workspace_members m ON m.user_id = u.id
JOIN workspaces w ON w.id = m.workspace_id
WHERE s.token_hash = $1 AND s.expires_at > now();

-- name: TouchSession :exec
UPDATE sessions SET last_seen_at = now() WHERE token_hash = $1;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE token_hash = $1;

-- name: DeleteExpiredSessions :execrows
DELETE FROM sessions WHERE expires_at <= now();
