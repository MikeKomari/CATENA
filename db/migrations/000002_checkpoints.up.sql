-- Signed checkpoints of each environment's chain head (ADR 0011).
CREATE TABLE checkpoints (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    environment_id uuid NOT NULL REFERENCES environments (id),
    seq            bigint NOT NULL CHECK (seq >= 1),
    head_hash      bytea NOT NULL CHECK (length(head_hash) = 32),
    issued_at      timestamptz NOT NULL,
    key_id         text NOT NULL CHECK (key_id ~ '^[0-9a-f]{16}$'),
    signature      bytea NOT NULL CHECK (length(signature) = 64),
    UNIQUE (environment_id, seq, key_id)
);
CREATE INDEX checkpoints_environment ON checkpoints (environment_id, seq DESC);

-- Append-only like events: the same trigger function rejects UPDATE, DELETE
-- and TRUNCATE for every role.
CREATE TRIGGER checkpoints_no_update_delete
    BEFORE UPDATE OR DELETE ON checkpoints
    FOR EACH ROW EXECUTE FUNCTION events_append_only();

CREATE TRIGGER checkpoints_no_truncate
    BEFORE TRUNCATE ON checkpoints
    FOR EACH STATEMENT EXECUTE FUNCTION events_append_only();

GRANT SELECT, INSERT ON checkpoints TO catena_app;
