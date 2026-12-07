-- Catena Audit v1 schema. Runs as catena_owner; the API connects as catena_app.

CREATE TABLE users (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    github_id   bigint UNIQUE,
    is_dev      boolean NOT NULL DEFAULT false,
    login       text NOT NULL,
    name        text,
    avatar_url  text,
    created_at  timestamptz NOT NULL DEFAULT now(),
    CHECK (github_id IS NOT NULL OR is_dev)
);
-- At most one dev user (ADR 0009).
CREATE UNIQUE INDEX users_single_dev ON users (is_dev) WHERE is_dev;

CREATE TABLE workspaces (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name        text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE workspace_members (
    workspace_id uuid NOT NULL REFERENCES workspaces (id),
    user_id      uuid NOT NULL REFERENCES users (id),
    role         text NOT NULL CHECK (role IN ('owner')),
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, user_id)
);
-- v1: one workspace per user.
CREATE UNIQUE INDEX workspace_members_one_per_user ON workspace_members (user_id);

CREATE TABLE sessions (
    token_hash   bytea PRIMARY KEY,
    user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    last_seen_at timestamptz
);
CREATE INDEX sessions_user ON sessions (user_id);

CREATE TABLE apps (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces (id),
    name         text NOT NULL,
    slug         text NOT NULL,
    is_system    boolean NOT NULL DEFAULT false,
    created_by   uuid NOT NULL REFERENCES users (id),
    created_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, slug)
);
CREATE UNIQUE INDEX apps_one_system_per_workspace ON apps (workspace_id) WHERE is_system;
CREATE INDEX apps_workspace_created ON apps (workspace_id, created_at DESC, id DESC);

CREATE TABLE environments (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    app_id      uuid NOT NULL REFERENCES apps (id),
    name        text NOT NULL,
    kind        text NOT NULL CHECK (kind IN ('live', 'test')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (app_id, name)
);

CREATE TABLE chain_heads (
    environment_id uuid PRIMARY KEY REFERENCES environments (id),
    seq            bigint NOT NULL DEFAULT 0 CHECK (seq >= 0),
    head_hash      bytea NOT NULL DEFAULT '\x0000000000000000000000000000000000000000000000000000000000000000'::bytea
                   CHECK (length(head_hash) = 32),
    updated_at     timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE api_keys (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    environment_id uuid NOT NULL REFERENCES environments (id),
    key_hash       text NOT NULL UNIQUE CHECK (key_hash ~ '^[0-9a-f]{64}$'),
    prefix         text NOT NULL CHECK (prefix IN ('ctn_live_', 'ctn_test_')),
    last4          text NOT NULL,
    created_by     uuid NOT NULL REFERENCES users (id),
    created_at     timestamptz NOT NULL DEFAULT now(),
    last_used_at   timestamptz,
    revoked_at     timestamptz
);
CREATE INDEX api_keys_environment ON api_keys (environment_id, created_at DESC, id DESC);

CREATE TABLE events (
    environment_id uuid NOT NULL REFERENCES environments (id),
    seq            bigint NOT NULL CHECK (seq >= 1),
    event_id       uuid NOT NULL,
    occurred_at    timestamptz NOT NULL,
    received_at    timestamptz NOT NULL,
    actor_type     text NOT NULL,
    actor_id       text NOT NULL,
    actor_display  text,
    action         text NOT NULL,
    target_type    text NOT NULL,
    target_id      text NOT NULL,
    target_display text,
    outcome        text NOT NULL CHECK (outcome IN ('success', 'failure')),
    context        jsonb,
    metadata       jsonb,
    request_hash   bytea NOT NULL CHECK (length(request_hash) = 32),
    prev_hash      bytea NOT NULL CHECK (length(prev_hash) = 32),
    hash           bytea NOT NULL CHECK (length(hash) = 32),
    PRIMARY KEY (environment_id, seq),
    UNIQUE (environment_id, event_id)
);
CREATE INDEX events_actor  ON events (environment_id, actor_id, seq);
CREATE INDEX events_action ON events (environment_id, action, seq);
CREATE INDEX events_target ON events (environment_id, target_type, target_id, seq);
CREATE INDEX events_occurred ON events (environment_id, occurred_at);

-- Append-only, second layer: reject UPDATE, DELETE and TRUNCATE for every role.
CREATE FUNCTION events_append_only() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'events is append-only: % is not allowed', TG_OP
        USING ERRCODE = 'insufficient_privilege';
END;
$$;

CREATE TRIGGER events_no_update_delete
    BEFORE UPDATE OR DELETE ON events
    FOR EACH ROW EXECUTE FUNCTION events_append_only();

CREATE TRIGGER events_no_truncate
    BEFORE TRUNCATE ON events
    FOR EACH STATEMENT EXECUTE FUNCTION events_append_only();

-- Runtime role. First layer: no UPDATE or DELETE on events.
GRANT SELECT, INSERT, UPDATE         ON users, workspaces, workspace_members, apps, environments, chain_heads, api_keys TO catena_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON sessions TO catena_app;
GRANT SELECT, INSERT                 ON events TO catena_app;
