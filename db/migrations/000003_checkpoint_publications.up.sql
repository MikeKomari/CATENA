-- Which checkpoints have been copied off the VM, and where (ADR 0012).
CREATE TABLE checkpoint_publications (
    checkpoint_id uuid NOT NULL REFERENCES checkpoints (id),
    target        text NOT NULL CHECK (length(target) BETWEEN 1 AND 200),
    location      text NOT NULL CHECK (length(location) BETWEEN 1 AND 500),
    published_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (checkpoint_id, target)
);

-- Append-only, like checkpoints and events.
CREATE TRIGGER checkpoint_publications_no_update_delete
    BEFORE UPDATE OR DELETE ON checkpoint_publications
    FOR EACH ROW EXECUTE FUNCTION events_append_only();

CREATE TRIGGER checkpoint_publications_no_truncate
    BEFORE TRUNCATE ON checkpoint_publications
    FOR EACH STATEMENT EXECUTE FUNCTION events_append_only();

GRANT SELECT, INSERT ON checkpoint_publications TO catena_app;
