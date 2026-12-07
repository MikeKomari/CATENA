# @mikekomari/catena

Node.js client for Catena Audit. Send audit events from your backend; Catena stores them in a tamper-evident hash chain.

**Server only.** A Catena API key can write events into your audit log. The SDK refuses to load in a browser so the key never ships to users.

## Install

```bash
npm install @mikekomari/catena
```

Node.js 20 or later. No runtime dependencies.

## Use

```ts
import { createAuditClient, flushOnShutdown } from "@mikekomari/catena";

const audit = createAuditClient({
  apiKey: process.env.CATENA_API_KEY!,     // ctn_live_… or ctn_test_…
  endpoint: process.env.CATENA_ENDPOINT!,  // e.g. https://audit.example.com
  onDrop: (event, reason) => console.warn("audit event dropped", event.event_id, reason),
});
flushOnShutdown(audit); // send what is queued on SIGTERM / SIGINT

audit.record({
  actor: { type: "user", id: "usr_42", display: "ana@example.com" },
  action: "user.login",
  target: { type: "user", id: "usr_42" },
  outcome: "success",
  context: { ip: "203.0.113.7", request_id: "req_123" },
  metadata: { method: "password" },
});
```

`record()` returns at once and never throws. The SDK fills in `event_id` (UUID v7) and `occurred_at` (now).

## Next.js on Vercel

Serverless functions freeze as soon as the response is sent, so queued events must be flushed with `after()`. Create the client lazily, so `next build` works without the key:

```ts
// lib/audit.ts
import "server-only";
import { after } from "next/server";
import { createAuditClient, type AuditClient, type AuditEventInput } from "@mikekomari/catena";

let client: AuditClient | null | undefined;

function getClient(): AuditClient | null {
  if (client !== undefined) return client;
  try {
    client = createAuditClient({ apiKey: process.env.CATENA_API_KEY ?? "", endpoint: process.env.CATENA_ENDPOINT ?? "" });
  } catch (err) {
    console.error(`[audit] disabled: ${(err as Error).message}`);
    client = null;
  }
  return client;
}

export function recordAudit(event: AuditEventInput): void {
  const audit = getClient();
  if (!audit) return;
  audit.record(event);
  after(() => audit.flush({ timeoutMs: 5000 }));
}
```

Call `recordAudit(...)` from server actions, route handlers or server components, never from client components, and not on the Edge runtime. Your Catena dashboard has the full guide at `/docs`, and a ready-made prompt for AI coding assistants on each environment's setup screen.

## What it does for you

| Behaviour | Default | Option |
|---|---|---|
| Batches events per request | up to 100 | `maxBatchSize` |
| Sends within | 1 s of the first queued event | `flushIntervalMs` |
| Retries network errors, 5xx and 429 | exponential backoff with jitter, 250 ms → 30 s, honours `Retry-After` | `retryBaseMs`, `retryMaxMs` |
| Request timeout | 10 s | `requestTimeoutMs` |
| Queue bound while the API is down | 10 000 events; the oldest is dropped and `onDrop` is called | `maxQueueSize` |

Retries are safe: each event keeps its `event_id`, and the server stores a repeated `event_id` once (`duplicate`).

Events are never retried when retrying cannot help. They go to `onDrop` with a reason:

| Reason | Meaning |
|---|---|
| `invalid` | Failed local checks (shape, action format, over 32 KB), or recorded after `shutdown()` |
| `queue_full` | Oldest event pushed out of a full queue |
| `rejected` | Server refused this event (validation error, or same `event_id` with a different body) |
| `request_rejected` | Server refused the whole request, e.g. revoked key (401) |

`stats()` returns `{ queued, sent, duplicates, dropped, retries }` for your metrics.

## Shutdown

- `await audit.flush({ timeoutMs })` sends everything queued so far.
- `await audit.shutdown({ timeoutMs })` flushes, then stops the client.
- `flushOnShutdown(audit)` does that on `SIGTERM`/`SIGINT` and before a natural exit, then lets the process exit as it would have.

## Limits of v1

**Events can be lost if the process crashes.** The queue lives in memory. A crash, `kill -9`, or an outage longer than the queue can absorb loses the events not yet sent. If an event must never be lost, write it to your own database in the same transaction as the business change, and forward it from there (an outbox). An outbox SDK is planned, not built.
