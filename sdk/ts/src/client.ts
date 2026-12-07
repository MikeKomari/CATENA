import type { AuditEventInput, ClientOptions, ClientStats, DropReason, Problem, WireEvent } from "./types.js";
import { uuidv7 } from "./uuid.js";

const MAX_EVENT_BYTES = 32 * 1024;
const ACTION = /^[a-z0-9_]+(\.[a-z0-9_]+)+$/;

export class BrowserNotSupportedError extends Error {
  constructor() {
    super(
      "@mikekomari/catena runs only on a server (Node.js). Catena API keys can write audit events, so they must " +
        "never be shipped to a browser where anyone can read them. Send audit events from your backend instead.",
    );
    this.name = "BrowserNotSupportedError";
  }
}

export interface AuditClient {
  /** Queue an event. Returns immediately and never throws. */
  record(event: AuditEventInput): void;
  /** Send everything queued so far. Resolves when the queue is empty or the timeout passes. */
  flush(options?: { timeoutMs?: number }): Promise<void>;
  /** Flush, then stop timers. record() after shutdown drops events. */
  shutdown(options?: { timeoutMs?: number }): Promise<void>;
  /** Counters for monitoring. */
  stats(): ClientStats;
}

type Resolved = Required<Omit<ClientOptions, "onDrop" | "onError" | "fetch">> & Pick<ClientOptions, "onDrop" | "onError"> & {
  fetch: typeof fetch;
};

function assertServer(): void {
  const g = globalThis as Record<string, unknown>;
  if (typeof g.window !== "undefined" && typeof g.document !== "undefined") throw new BrowserNotSupportedError();
}

/** Create a client. Throws only for invalid options or when loaded in a browser. */
export function createAuditClient(options: ClientOptions): AuditClient {
  assertServer();
  if (!options || typeof options.apiKey !== "string" || !/^ctn_(live|test)_[0-9A-Za-z]{43}$/.test(options.apiKey)) {
    throw new TypeError("createAuditClient: apiKey must be a Catena key (ctn_live_… or ctn_test_…). Is CATENA_API_KEY set?");
  }
  let endpoint: URL;
  try {
    endpoint = new URL("/v1/events", options.endpoint);
  } catch {
    throw new TypeError("createAuditClient: endpoint must be an absolute URL, e.g. https://audit.example.com");
  }
  const fetchImpl = options.fetch ?? globalThis.fetch;
  if (typeof fetchImpl !== "function") throw new TypeError("createAuditClient: global fetch is unavailable (Node.js 20+ required)");
  const cfg: Resolved = {
    apiKey: options.apiKey,
    endpoint: endpoint.toString(),
    maxBatchSize: clamp(options.maxBatchSize ?? 100, 1, 100),
    flushIntervalMs: Math.max(0, options.flushIntervalMs ?? 1000),
    maxQueueSize: Math.max(100, options.maxQueueSize ?? 10_000),
    retryBaseMs: Math.max(1, options.retryBaseMs ?? 250),
    retryMaxMs: Math.max(1, options.retryMaxMs ?? 30_000),
    requestTimeoutMs: Math.max(1, options.requestTimeoutMs ?? 10_000),
    onDrop: options.onDrop,
    onError: options.onError,
    fetch: fetchImpl,
  };
  return new Client(cfg);
}

function clamp(n: number, lo: number, hi: number): number {
  return Math.min(hi, Math.max(lo, Math.floor(n)));
}

class RetryableError extends Error {
  constructor(message: string, readonly retryAfterMs?: number) {
    super(message);
  }
}

class Client implements AuditClient {
  private queue: WireEvent[] = [];
  /** The batch being sent. Kept apart from the queue so overflow never removes it mid-request. */
  private inflight: WireEvent[] = [];
  private timer: NodeJS.Timeout | undefined;
  private sending: Promise<void> | undefined;
  private attempt = 0;
  private closed = false;
  private readonly counters: Omit<ClientStats, "queued"> = { sent: 0, duplicates: 0, dropped: 0, retries: 0 };
  private waiters: (() => void)[] = [];

  constructor(private readonly cfg: Resolved) {}

  record(input: AuditEventInput): void {
    try {
      if (this.closed) return this.drop(toWireLoose(input), "invalid");
      const event = toWire(input);
      if (!event) return this.drop(toWireLoose(input), "invalid");
      this.queue.push(event);
      while (this.queue.length > 0 && this.queue.length + this.inflight.length > this.cfg.maxQueueSize) {
        this.drop(this.queue.shift()!, "queue_full");
      }
      if (this.queue.length >= this.cfg.maxBatchSize) this.kick(0);
      else this.kick(this.cfg.flushIntervalMs);
    } catch (err) {
      this.report(err);
    }
  }

  async flush(options: { timeoutMs?: number } = {}): Promise<void> {
    const deadline = options.timeoutMs ?? 30_000;
    if (this.closed || (this.queue.length === 0 && !this.sending)) return;
    let timeout: NodeJS.Timeout | undefined;
    const drained = new Promise<void>((resolve) => {
      this.waiters.push(resolve);
      this.kick(0);
    });
    const timedOut = new Promise<void>((resolve) => {
      timeout = setTimeout(resolve, deadline);
    });
    await Promise.race([drained, timedOut]);
    clearTimeout(timeout);
  }

  async shutdown(options: { timeoutMs?: number } = {}): Promise<void> {
    await this.flush(options);
    this.closed = true;
    if (this.timer) clearTimeout(this.timer);
    this.timer = undefined;
  }

  stats(): ClientStats {
    return { queued: this.queue.length + this.inflight.length, ...this.counters };
  }

  /** Schedule a send in `delayMs`, keeping the earliest pending schedule. */
  private kick(delayMs: number): void {
    if (this.sending || this.closed) return; // the send loop reschedules itself when done
    if (this.timer) {
      if (delayMs > 0) return;
      clearTimeout(this.timer);
    }
    this.timer = setTimeout(() => {
      this.timer = undefined;
      this.sending = this.sendLoop().finally(() => {
        this.sending = undefined;
        if (this.queue.length > 0 && !this.closed) this.kick(this.waiters.length ? 0 : this.cfg.flushIntervalMs);
        else this.resolveWaiters();
      });
    }, delayMs);
    this.timer.unref?.(); // never keep the process alive just for this timer
  }

  private resolveWaiters(): void {
    const w = this.waiters;
    this.waiters = [];
    for (const resolve of w) resolve();
  }

  /** Sends batches in order, one request at a time. */
  private async sendLoop(): Promise<void> {
    while (this.queue.length > 0 || this.inflight.length > 0) {
      if (this.inflight.length === 0) this.inflight = this.queue.splice(0, this.cfg.maxBatchSize);
      const batch = this.inflight;
      try {
        await this.post(batch);
        this.inflight = [];
        this.attempt = 0;
      } catch (err) {
        if (!(err instanceof RetryableError)) {
          // Request-level refusal (401, 400, 413…): retrying cannot succeed.
          this.inflight = [];
          for (const e of batch) this.drop(e, "request_rejected");
          this.report(err);
          continue;
        }
        this.report(err);
        this.counters.retries++;
        const delay = this.backoff(err.retryAfterMs);
        this.attempt++;
        await sleep(delay);
        if (this.closed) return;
      }
    }
  }

  /** Exponential backoff with full jitter, never less than Retry-After. */
  private backoff(retryAfterMs?: number): number {
    const cap = Math.min(this.cfg.retryMaxMs, this.cfg.retryBaseMs * 2 ** Math.min(this.attempt, 20));
    const jittered = Math.random() * cap;
    return Math.max(jittered, retryAfterMs ?? 0);
  }

  private async post(batch: WireEvent[]): Promise<void> {
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), this.cfg.requestTimeoutMs);
    let res: Response;
    try {
      res = await this.cfg.fetch(this.cfg.endpoint, {
        method: "POST",
        headers: { Authorization: `Bearer ${this.cfg.apiKey}`, "Content-Type": "application/json" },
        body: JSON.stringify({ events: batch }),
        signal: controller.signal,
      });
    } catch (err) {
      throw new RetryableError(`catena: network error: ${(err as Error).message}`);
    } finally {
      clearTimeout(timeout);
    }
    if (res.status === 429 || res.status >= 500) {
      const ra = Number(res.headers.get("retry-after"));
      await res.body?.cancel();
      throw new RetryableError(`catena: HTTP ${res.status}`, Number.isFinite(ra) && ra > 0 ? ra * 1000 : undefined);
    }
    if (!res.ok) {
      const p = (await res.json().catch(() => undefined)) as Problem | undefined;
      throw new Error(`catena: request rejected (HTTP ${res.status}${p?.detail ? `: ${p.detail}` : ""})`);
    }
    const body = (await res.json()) as {
      results: { index: number; status: string; error?: Problem }[];
    };
    for (const r of body.results) {
      const event = batch[r.index];
      if (!event) continue;
      if (r.status === "created") this.counters.sent++;
      else if (r.status === "duplicate") this.counters.duplicates++;
      else this.drop(event, "rejected", r.error);
    }
  }

  private drop(event: WireEvent, reason: DropReason, problem?: Problem): void {
    this.counters.dropped++;
    try {
      this.cfg.onDrop?.(event, reason, problem);
    } catch {
      // onDrop must not break record() or the send loop.
    }
  }

  private report(err: unknown): void {
    try {
      this.cfg.onError?.(err instanceof Error ? err : new Error(String(err)));
    } catch {
      // ignore
    }
  }
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms).unref?.());
}

function toWireLoose(input: AuditEventInput): WireEvent {
  const i = (input ?? {}) as Partial<AuditEventInput>;
  return { ...(i as AuditEventInput), event_id: String(i.event_id ?? ""), occurred_at: String(i.occurred_at ?? "") };
}

/** Builds the wire event, or undefined if it would be rejected anyway. */
function toWire(input: AuditEventInput): WireEvent | undefined {
  if (!input || typeof input !== "object") return undefined;
  const { actor, action, target, outcome } = input;
  if (!actor || !["user", "service", "agent"].includes(actor.type) || !actor.id) return undefined;
  if (typeof action !== "string" || action.length > 100 || !ACTION.test(action)) return undefined;
  if (!target || !target.type || !target.id) return undefined;
  if (outcome !== "success" && outcome !== "failure") return undefined;
  const occurred = input.occurred_at === undefined ? new Date() : new Date(input.occurred_at);
  if (Number.isNaN(occurred.getTime())) return undefined;
  const event: WireEvent = {
    event_id: input.event_id ?? uuidv7(),
    occurred_at: occurred.toISOString(),
    actor,
    action,
    target,
    outcome,
  };
  if (input.context) event.context = input.context;
  if (input.metadata !== undefined) event.metadata = input.metadata;
  if (Buffer.byteLength(JSON.stringify(event)) > MAX_EVENT_BYTES) return undefined;
  return event;
}
