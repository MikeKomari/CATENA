// Mirrors api/openapi.yaml.

export type Problem = {
  type: string;
  title: string;
  status: number;
  detail?: string;
  request_id?: string;
  errors?: { field: string; message: string }[];
};

export type Page<T> = { data: T[]; next_cursor: string | null };

export type Me = {
  user: { id: string; login: string; name: string | null; avatar_url: string | null };
  workspace: { id: string; name: string; role: "owner" };
};

export type App = { id: string; name: string; slug: string; is_system: boolean; created_at: string };

export type EnvironmentKind = "live" | "test";

export type Environment = {
  id: string;
  app_id: string;
  name: string;
  kind: EnvironmentKind;
  created_at: string;
};

export type ApiKey = {
  id: string;
  environment_id: string;
  prefix: "ctn_live_" | "ctn_test_";
  last4: string;
  created_by: string;
  created_at: string;
  last_used_at: string | null;
  revoked_at: string | null;
};

export type ApiKeyCreated = ApiKey & { key: string; env_var: "CATENA_API_KEY" };

export type AppCreated = { app: App; environment: Environment; key: ApiKeyCreated };

export type AuditEvent = {
  environment_id: string;
  seq: number;
  event_id: string;
  occurred_at: string;
  received_at: string;
  actor: { type: "user" | "service" | "agent"; id: string; display?: string };
  action: string;
  target: { type: string; id: string; display?: string };
  outcome: "success" | "failure";
  context?: { ip?: string; user_agent?: string; request_id?: string };
  metadata?: Record<string, unknown>;
  prev_hash: string;
  hash: string;
};

export type EnvironmentStatus = {
  environment_id: string;
  event_count: number;
  first_event_at: string | null;
  first_app_event_at: string | null;
  last_event_at: string | null;
};

/** A signed statement of a chain's head (ADR 0011). */
export type Checkpoint = {
  version: 1;
  environment_id: string;
  seq: number;
  head_hash: string;
  issued_at: string;
  key_id: string;
  signature: string;
};

export type CheckpointKey = { algorithm: "ed25519"; key_id: string; public_key: string; publishing: boolean };

export type VerifyResult = {
  ok: boolean;
  checked: number;
  head_seq?: number;
  head_hash?: string;
  broken_seq?: number;
  reason?: "gap" | "prev_hash_mismatch" | "hash_mismatch" | "head_mismatch";
};
