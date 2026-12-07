/** Who performed the action. */
export interface Actor {
  type: "user" | "service" | "agent";
  id: string;
  display?: string;
}

/** What the action was performed on. */
export interface Target {
  type: string;
  id: string;
  display?: string;
}

/** Optional request context. */
export interface EventContext {
  ip?: string;
  user_agent?: string;
  request_id?: string;
}

/** An audit event as passed to record(). event_id and occurred_at are filled in for you. */
export interface AuditEventInput {
  actor: Actor;
  /** noun.verb, lower case, e.g. "user.login" or "invoice.line_item.delete". */
  action: string;
  target: Target;
  outcome: "success" | "failure";
  context?: EventContext;
  /** JSON object, at most 8 KB. */
  metadata?: Record<string, unknown>;
  /** Override the generated UUID v7 (for example, to dedupe your own retries). */
  event_id?: string;
  /** Override the timestamp (default: now). Date or RFC 3339 string. */
  occurred_at?: Date | string;
}

/** An event as sent on the wire. */
export interface WireEvent extends Omit<AuditEventInput, "occurred_at" | "event_id"> {
  event_id: string;
  occurred_at: string;
}

export type DropReason =
  /** The bounded queue was full; the oldest event was dropped. */
  | "queue_full"
  /** The event failed local checks (shape or size) and was never sent. */
  | "invalid"
  /** The server refused the event (validation error or conflict). Retrying will not help. */
  | "rejected"
  /** The server refused the whole request (bad key, revoked key, malformed request). */
  | "request_rejected";

export interface Problem {
  type: string;
  title: string;
  status: number;
  detail?: string;
  errors?: { field: string; message: string }[];
}

export interface ClientOptions {
  /** The environment's API key (ctn_live_… or ctn_test_…). Keep it on your backend. */
  apiKey: string;
  /** API base URL, e.g. https://audit.example.com. */
  endpoint: string;
  /** Events per request, 1-100. Default 100. */
  maxBatchSize?: number;
  /** Send at most this long after an event is recorded. Default 1000 ms. */
  flushIntervalMs?: number;
  /** Events kept in memory while the API is slow or down. Default 10 000, minimum 100. */
  maxQueueSize?: number;
  /** First retry delay. Default 250 ms; doubles each attempt, with jitter. */
  retryBaseMs?: number;
  /** Longest retry delay. Default 30 000 ms. */
  retryMaxMs?: number;
  /** Per-request timeout. Default 10 000 ms. */
  requestTimeoutMs?: number;
  /** Called for every event that will never be stored. Must not throw. */
  onDrop?: (event: WireEvent, reason: DropReason, problem?: Problem) => void;
  /** Called for transport errors and rejected requests (for your logs). Must not throw. */
  onError?: (error: Error) => void;
  /** Inject fetch (tests). Default: global fetch. */
  fetch?: typeof fetch;
}

export interface ClientStats {
  queued: number;
  sent: number;
  duplicates: number;
  dropped: number;
  retries: number;
}
