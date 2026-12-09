-- name: SilentEnvironments :many
-- Live, non-system environments whose newest event was received before
-- @before (ADR 0014). Reads each head event by primary key.
SELECT en.id AS environment_id, en.name AS environment_name,
       a.id AS app_id, a.name AS app_name,
       h.seq AS head_seq, e.received_at AS last_received_at
FROM chain_heads h
JOIN environments en ON en.id = h.environment_id
JOIN apps a ON a.id = en.app_id
JOIN events e ON e.environment_id = h.environment_id AND e.seq = h.seq
WHERE h.seq > 0
  AND en.kind = 'live'
  AND NOT a.is_system
  AND e.received_at < @before
ORDER BY e.received_at;
