-- name: InsertCheckpoint :one
INSERT INTO checkpoints (environment_id, seq, head_hash, issued_at, key_id, signature)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (environment_id, seq, key_id) DO NOTHING
RETURNING *;

-- name: LatestCheckpoint :one
SELECT * FROM checkpoints
WHERE environment_id = $1 AND key_id = $2
ORDER BY seq DESC
LIMIT 1;

-- name: GetCheckpointAt :one
SELECT * FROM checkpoints WHERE environment_id = $1 AND seq = $2 AND key_id = $3;

-- name: ListCheckpoints :many
SELECT * FROM checkpoints
WHERE environment_id = @environment_id
  AND (sqlc.narg(before_seq)::bigint IS NULL OR seq < sqlc.narg(before_seq))
ORDER BY seq DESC, key_id
LIMIT @lim;

-- name: EnvironmentsNeedingCheckpoint :many
-- Environments whose head has moved past their newest checkpoint for this key.
SELECT h.environment_id, h.seq
FROM chain_heads h
WHERE h.seq > 0
  AND h.seq > COALESCE((SELECT max(c.seq) FROM checkpoints c
                        WHERE c.environment_id = h.environment_id AND c.key_id = @key_id), 0);
