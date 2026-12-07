-- Development only. Never run against production: it destroys audit data.
DROP TABLE IF EXISTS events, api_keys, chain_heads, environments, apps, sessions, workspace_members, workspaces, users CASCADE;
DROP FUNCTION IF EXISTS events_append_only();
