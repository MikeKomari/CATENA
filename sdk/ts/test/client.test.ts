import { createServer, type IncomingMessage, type Server, type ServerResponse } from "node:http";
import type { AddressInfo } from "node:net";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createAuditClient, BrowserNotSupportedError, uuidv7, type WireEvent } from "../src/index.js";

const KEY = "ctn_test_" + "a".repeat(43);

type Handler = (body: { events: WireEvent[] }, req: IncomingMessage, res: ServerResponse) => void;

interface Mock {
  url: string;
  requests: { events: WireEvent[]; auth?: string }[];
  close: () => Promise<void>;
}

const servers: Server[] = [];

async function mockServer(handler: Handler): Promise<Mock> {
  const requests: Mock["requests"] = [];
  const server = createServer((req, res) => {
    let raw = "";
    req.on("data", (c) => (raw += c));
    req.on("end", () => {
      const body = JSON.parse(raw) as { events: WireEvent[] };
      requests.push({ events: body.events, auth: req.headers.authorization });
      handler(body, req, res);
    });
  });
  servers.push(server);
  await new Promise<void>((r) => server.listen(0, "127.0.0.1", r));
  const { port } = server.address() as AddressInfo;
  return {
    url: `http://127.0.0.1:${port}`,
    requests,
    close: () => new Promise((r) => server.close(() => r())),
  };
}

function created(body: { events: WireEvent[] }, _req: IncomingMessage, res: ServerResponse) {
  const results = body.events.map((e, index) => ({ index, event_id: e.event_id, status: "created", seq: index + 1 }));
  res.writeHead(200, { "Content-Type": "application/json" });
  res.end(JSON.stringify({ results, summary: { created: results.length, duplicate: 0, conflict: 0, invalid: 0 } }));
}

const event = (i = 0) => ({
  actor: { type: "user" as const, id: `u_${i}` },
  action: "user.login",
  target: { type: "user", id: `u_${i}` },
  outcome: "success" as const,
});

afterEach(async () => {
  vi.unstubAllGlobals();
  await Promise.all(servers.splice(0).map((s) => new Promise((r) => s.close(() => r(undefined)))));
});

describe("createAuditClient", () => {
  it("rejects a malformed key without echoing it", () => {
    expect(() => createAuditClient({ apiKey: "secret-value", endpoint: "http://x" })).toThrow(/ctn_live_/);
    try {
      createAuditClient({ apiKey: "secret-value", endpoint: "http://x" });
    } catch (e) {
      expect(String(e)).not.toContain("secret-value");
    }
  });

  it("rejects a relative endpoint", () => {
    expect(() => createAuditClient({ apiKey: KEY, endpoint: "/v1" })).toThrow(/absolute URL/);
  });

  it("refuses to run in a browser", () => {
    vi.stubGlobal("window", {});
    vi.stubGlobal("document", {});
    expect(() => createAuditClient({ apiKey: KEY, endpoint: "http://x" })).toThrow(BrowserNotSupportedError);
    expect(() => createAuditClient({ apiKey: KEY, endpoint: "http://x" })).toThrow(/never be shipped to a browser/);
  });
});

describe("uuidv7", () => {
  it("has version 7, the RFC variant and the timestamp prefix", () => {
    const id = uuidv7(0x0189_abcd_ef01);
    expect(id).toMatch(/^0189abcd-ef01-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
    expect(uuidv7(2000) > uuidv7(1000)).toBe(true);
  });
});

describe("record and flush", () => {
  it("fills event_id and occurred_at, sends the key as a Bearer token", async () => {
    const m = await mockServer(created);
    const c = createAuditClient({ apiKey: KEY, endpoint: m.url });
    c.record({ ...event(), metadata: { plan: "pro" } });
    await c.flush();
    expect(m.requests).toHaveLength(1);
    const [e] = m.requests[0]!.events;
    expect(e!.event_id).toMatch(/^[0-9a-f-]{36}$/);
    expect(new Date(e!.occurred_at).toISOString()).toBe(e!.occurred_at);
    expect(e!.metadata).toEqual({ plan: "pro" });
    expect(m.requests[0]!.auth).toBe(`Bearer ${KEY}`);
    expect(c.stats()).toMatchObject({ queued: 0, sent: 1, dropped: 0 });
  });

  it("batches up to maxBatchSize events per request", async () => {
    const m = await mockServer(created);
    const c = createAuditClient({ apiKey: KEY, endpoint: m.url, flushIntervalMs: 60_000 });
    for (let i = 0; i < 250; i++) c.record(event(i));
    await c.flush();
    expect(m.requests.map((r) => r.events.length)).toEqual([100, 100, 50]);
    expect(c.stats().sent).toBe(250);
  });

  it("sends on its own after flushIntervalMs", async () => {
    const m = await mockServer(created);
    const c = createAuditClient({ apiKey: KEY, endpoint: m.url, flushIntervalMs: 50 });
    c.record(event());
    await vi.waitFor(() => expect(m.requests).toHaveLength(1), { timeout: 2000 });
  });

  it("record never throws, even for garbage, and reports invalid events to onDrop", () => {
    const onDrop = vi.fn();
    const c = createAuditClient({ apiKey: KEY, endpoint: "http://127.0.0.1:1", onDrop });
    expect(() => c.record(undefined as never)).not.toThrow();
    expect(() => c.record({ ...event(), action: "Login" })).not.toThrow();
    expect(() => c.record({ ...event(), metadata: { blob: "x".repeat(40_000) } })).not.toThrow();
    expect(onDrop).toHaveBeenCalledTimes(3);
    expect(onDrop.mock.calls.every((call) => call[1] === "invalid")).toBe(true);
  });

  it("a throwing onDrop does not break record", () => {
    const c = createAuditClient({
      apiKey: KEY,
      endpoint: "http://127.0.0.1:1",
      onDrop: () => {
        throw new Error("boom");
      },
    });
    expect(() => c.record({ ...event(), action: "bad" })).not.toThrow();
  });
});

describe("retries", () => {
  it("retries 5xx and network errors with backoff, then succeeds", async () => {
    let n = 0;
    const m = await mockServer((body, req, res) => {
      n++;
      if (n === 1) return res.writeHead(503).end();
      if (n === 2) return req.socket.destroy();
      created(body, req, res);
    });
    const onError = vi.fn();
    const c = createAuditClient({ apiKey: KEY, endpoint: m.url, retryBaseMs: 5, onError });
    c.record(event());
    await c.flush({ timeoutMs: 5000 });
    expect(n).toBe(3);
    expect(c.stats()).toMatchObject({ sent: 1, retries: 2, queued: 0 });
    expect(onError).toHaveBeenCalledTimes(2);
    // Same event_id on every attempt, so the server dedupes a retry that already landed.
    const ids = new Set(m.requests.map((r) => r.events[0]!.event_id));
    expect(ids.size).toBe(1);
  });

  it("waits at least Retry-After on 429", async () => {
    let n = 0;
    const times: number[] = [];
    const m = await mockServer((body, req, res) => {
      times.push(Date.now());
      if (n++ === 0) return res.writeHead(429, { "Retry-After": "1" }).end();
      created(body, req, res);
    });
    const c = createAuditClient({ apiKey: KEY, endpoint: m.url, retryBaseMs: 1 });
    c.record(event());
    await c.flush({ timeoutMs: 5000 });
    expect(times).toHaveLength(2);
    expect(times[1]! - times[0]!).toBeGreaterThanOrEqual(950);
  });

  it("does not retry a 401; drops the batch with request_rejected", async () => {
    const m = await mockServer((_b, _r, res) => {
      res.writeHead(401, { "Content-Type": "application/problem+json" });
      res.end(JSON.stringify({ type: "urn:catena:problem:unauthenticated", title: "Unauthenticated", status: 401 }));
    });
    const onDrop = vi.fn();
    const c = createAuditClient({ apiKey: KEY, endpoint: m.url, onDrop });
    c.record(event());
    c.record(event(1));
    await c.flush();
    expect(m.requests).toHaveLength(1);
    expect(onDrop).toHaveBeenCalledTimes(2);
    expect(onDrop.mock.calls[0]![1]).toBe("request_rejected");
  });

  it("counts duplicates and drops per-event rejections with the problem", async () => {
    const m = await mockServer((body, _req, res) => {
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(
        JSON.stringify({
          results: [
            { index: 0, event_id: body.events[0]!.event_id, status: "duplicate", seq: 7 },
            {
              index: 1,
              event_id: body.events[1]!.event_id,
              status: "conflict",
              error: { type: "urn:catena:problem:conflict", title: "Conflict", status: 409 },
            },
          ],
          summary: { created: 0, duplicate: 1, conflict: 1, invalid: 0 },
        }),
      );
    });
    const onDrop = vi.fn();
    const c = createAuditClient({ apiKey: KEY, endpoint: m.url, onDrop });
    c.record(event(0));
    c.record(event(1));
    await c.flush();
    expect(c.stats()).toMatchObject({ duplicates: 1, dropped: 1, sent: 0 });
    expect(onDrop.mock.calls[0]![1]).toBe("rejected");
    expect(onDrop.mock.calls[0]![2].status).toBe(409);
  });
});

describe("bounded queue", () => {
  it("drops the oldest queued event when full and never the batch in flight", async () => {
    let release!: () => void;
    const gate = new Promise<void>((r) => (release = r));
    const m = await mockServer((body, req, res) => void gate.then(() => created(body, req, res)));
    const dropped: string[] = [];
    const c = createAuditClient({
      apiKey: KEY,
      endpoint: m.url,
      maxQueueSize: 100,
      maxBatchSize: 10,
      flushIntervalMs: 0,
      onDrop: (e, reason) => reason === "queue_full" && dropped.push(e.actor.id),
    });
    for (let i = 0; i < 10; i++) c.record(event(i)); // becomes the in-flight batch
    await vi.waitFor(() => expect(m.requests).toHaveLength(1));
    for (let i = 10; i < 105; i++) c.record(event(i)); // 10 in flight + 95 queued = 105 > 100
    expect(dropped).toEqual(["u_10", "u_11", "u_12", "u_13", "u_14"]);
    expect(c.stats().queued).toBe(100);
    release();
    await c.flush();
    expect(m.requests[0]!.events.map((e) => e.actor.id)).toEqual(Array.from({ length: 10 }, (_, i) => `u_${i}`));
    expect(c.stats()).toMatchObject({ queued: 0, sent: 100, dropped: 5 });
  });
});

describe("shutdown", () => {
  it("flushes, then drops events recorded afterwards", async () => {
    const m = await mockServer(created);
    const onDrop = vi.fn();
    const c = createAuditClient({ apiKey: KEY, endpoint: m.url, flushIntervalMs: 60_000, onDrop });
    c.record(event());
    await c.shutdown();
    expect(m.requests).toHaveLength(1);
    c.record(event(1));
    expect(onDrop).toHaveBeenCalledTimes(1);
    expect(c.stats().queued).toBe(0);
  });

  it("flush gives up after timeoutMs while the API is down", async () => {
    const m = await mockServer((_b, _r, res) => res.writeHead(503).end());
    const c = createAuditClient({ apiKey: KEY, endpoint: m.url, retryBaseMs: 50 });
    c.record(event());
    const t = Date.now();
    await c.shutdown({ timeoutMs: 300 });
    expect(Date.now() - t).toBeLessThan(1500);
    expect(c.stats().queued).toBe(1);
  });
});
