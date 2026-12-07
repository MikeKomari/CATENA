<!-- Generated from web/src/lib/integration.ts by `npm run docs:gen` in web/. Edit that file, not this one. -->

# Integrate Catena Audit

## What you are adding

Catena Audit keeps a permanent, tamper-evident record of who did what in your app. Your backend sends an event for each important action (a sign-in, a settings change, a delete), and you can browse and verify them in the Catena dashboard. Setup takes about five minutes: one package, one helper file, one line per action.

This guide is for Next.js apps on Vercel. Other Node.js servers and plain HTTP are covered at the end.

## 1. Get a key per environment

In the Catena dashboard, add your app. Each Catena environment has its own key, and a key can only write events, never read them. Create two environments so test traffic never mixes with real records:

| Vercel environment | Catena environment | Key starts with |
|---|---|---|
| Production | `prod` (live) | `ctn_live_` |
| Preview and Development | `preview` (test) | `ctn_test_` |

The key is shown once. Put it straight into Vercel (Project, Settings, Environment Variables) as `CATENA_API_KEY`, scoped to the matching Vercel environment, together with `CATENA_ENDPOINT`. For local development put both in `.env.local`, which Next.js already ignores in git.

`.env.local`

```bash
CATENA_ENDPOINT=https://audit.example.com
CATENA_API_KEY=ctn_test_...   # from the Catena dashboard; never commit it
```

## 2. Install the SDK

```bash
npm install @mikekomari/catena
```

It runs on the server only. If it is ever imported into browser code it refuses to load, because anyone could read a key shipped to the browser.

## 3. Add the helper file

Create this file once and use `recordAudit` everywhere. It creates the client lazily (so `next build` works without the key), never throws (a Catena problem never breaks your request), and uses `after()` so Vercel delivers the events after your response is sent.

`lib/audit.ts`

```ts
import "server-only";
import { after } from "next/server";
import { createAuditClient, type AuditClient, type AuditEventInput } from "@mikekomari/catena";

let client: AuditClient | null | undefined;

// Created on first use, not at import: `next build` loads this file without your secrets.
function getClient(): AuditClient | null {
  if (client !== undefined) return client;
  try {
    client = createAuditClient({
      apiKey: process.env.CATENA_API_KEY ?? "",
      endpoint: process.env.CATENA_ENDPOINT ?? "",
      onDrop: (event, reason) => console.error(`[audit] dropped ${event.action}: ${reason}`),
    });
  } catch (err) {
    console.error(`[audit] disabled: ${(err as Error).message}`);
    client = null;
  }
  return client;
}

/** Record an audit event. Never throws; sends after the response, so it adds no latency. */
export function recordAudit(event: AuditEventInput): void {
  const audit = getClient();
  if (!audit) return;
  audit.record(event);
  // On Vercel the function freezes once the response is sent; after() keeps it
  // alive until the events are delivered.
  after(() => audit.flush({ timeoutMs: 5000 }));
}

/** Request context for an event: caller IP, user agent and Vercel request id. */
export function auditContext(headers: Headers) {
  return {
    ip: headers.get("x-forwarded-for")?.split(",")[0]?.trim() || undefined,
    user_agent: headers.get("user-agent") || undefined,
    request_id: headers.get("x-vercel-id") || undefined,
  };
}
```

If your project has no `server-only` package yet, run `npm install server-only`. It makes the build fail if this file is ever imported from a client component.

## 4. Record events where things happen

Call `recordAudit` right after the action succeeds or fails, in a server action, route handler or server component. Two examples:

`app/settings/actions.ts`

```ts
"use server";
import { headers } from "next/headers";
import { recordAudit, auditContext } from "@/lib/audit";

export async function updateInvoiceEmail(userId: string, workspaceId: string, email: string) {
  const old = await db.workspace.getInvoiceEmail(workspaceId);
  await db.workspace.setInvoiceEmail(workspaceId, email);

  recordAudit({
    actor: { type: "user", id: userId },
    action: "settings.update",
    target: { type: "workspace", id: workspaceId },
    outcome: "success",
    context: auditContext(await headers()),
    metadata: { field: "invoice_email", from: old, to: email },
  });
}
```

`app/api/login/route.ts`

```ts
import { recordAudit, auditContext } from "@/lib/audit";

export async function POST(request: Request) {
  const { email, password } = await request.json();
  const user = await verifyPassword(email, password);

  recordAudit({
    actor: { type: "user", id: user?.id ?? "anonymous", display: email },
    action: "user.login",
    target: { type: "user", id: user?.id ?? "unknown" },
    outcome: user ? "success" : "failure",
    context: auditContext(request.headers),
    metadata: user ? { method: "password" } : { reason: "wrong_password" },
  });

  if (!user) return Response.json({ error: "Invalid credentials" }, { status: 401 });
  return startSession(user);
}
```

Every event has four required parts:

| Field | Meaning | Example |
|---|---|---|
| `actor` | Who did it: `type` is `user`, `service` or `agent`, plus your own `id` | `{ type: "user", id: "usr_42" }` |
| `action` | What happened, as `noun.verb` in lower case | `invoice.delete` |
| `target` | What it was done to: any `type` and `id` | `{ type: "invoice", id: "inv_19" }` |
| `outcome` | `success` or `failure` | `failure` |

Optional: `context` (use `auditContext()`), `metadata` (a small JSON object, at most 8 KB), and `display` names on actor and target to make the dashboard easier to read.

## 5. What to record

Record actions someone might later ask about: security, access, money and deletes. Do not record page views or ordinary reads.

| Action | When | Target |
|---|---|---|
| `user.signup` | An account is created | the new user |
| `user.login` | Every sign-in attempt, success and failure | the user |
| `user.logout` | A user signs out | the user |
| `user.password_change` | Password changed or reset | the user |
| `user.mfa_enable` / `user.mfa_disable` | Two-factor turned on or off | the user |
| `user.email_change` | Sign-in email changed | the user |
| `user.delete` | An account is deleted | the user |
| `member.invite` / `member.role_change` / `member.remove` | Who can access what changes | the member |
| `settings.update` | A setting that matters changes (billing email, security options) | the workspace or project |
| `billing.plan_change` | Plan, seats or payment method changes | the subscription |
| `data.export` | Someone downloads data in bulk | what was exported |
| `<thing>.delete` | Anything important is deleted, e.g. `invoice.delete` | the deleted record |
| `admin.impersonate` | Staff act as a customer | the customer |

Record failures too, especially failed sign-ins: they are what you look for after an attack. Put the reason in `metadata`, e.g. `{ reason: "wrong_password" }`.

## 6. Never put secrets in events

Audit events are kept forever and cannot be edited or deleted: that is what makes them trustworthy. So never put these in an event:

- passwords, password hashes, tokens, API keys, session ids or one-time codes
- full card numbers, bank details or government ids
- document or message contents

Use your own ids in `id` fields. Put an email or name in `display` only if you are comfortable keeping it permanently.

## 7. Check it works

- Run your app locally with the `ctn_test_` key and do the action once.
- In the Catena dashboard, the app's setup screen turns green when the first event arrives, or open the Events page.
- Click "Verify chain": it should say Chain OK.
- Deploy to a Vercel preview and repeat with the preview key before going to production.

## Troubleshooting

| You see | Cause | Fix |
|---|---|---|
| `[audit] disabled: … Is CATENA_API_KEY set?` | The key is missing or mistyped in this environment | Set `CATENA_API_KEY` for this Vercel environment and redeploy |
| No events arrive from Vercel, but they do locally | `flush` is not awaited after the response | Use `recordAudit` from `lib/audit.ts`, which calls `after()` |
| `[audit] dropped …: request_rejected` | The key was revoked or belongs to another Catena install | Create a new key in the dashboard and update Vercel |
| `[audit] dropped …: invalid` | The event broke a rule, e.g. action `UserLogin` instead of `user.login`, or over 32 KB | Fix the event shape |
| `[audit] dropped …: rejected` | Catena refused that event, e.g. the same `event_id` sent with a different body | Let the SDK generate `event_id` |
| Build error: `server-only` cannot be imported from a Client Component | `lib/audit.ts` was imported into browser code | Call it from a server action or route handler instead |
| Error about `node:crypto` in an Edge function | The SDK needs the Node.js runtime | Remove `export const runtime = "edge"` from that route |

## Other Node.js servers and plain HTTP

On a long-running server (Express, Fastify, Nest) create one client at startup. It batches events in the background and sends what is left on shutdown.

```ts
import { createAuditClient, flushOnShutdown } from "@mikekomari/catena";

// Long-running servers (Express, Fastify, Nest): one client for the whole process.
const audit = createAuditClient({
  apiKey: process.env.CATENA_API_KEY!,
  endpoint: process.env.CATENA_ENDPOINT!,
});
flushOnShutdown(audit); // sends what is queued on SIGTERM / SIGINT

audit.record({
  actor: { type: "user", id: "usr_42" },
  action: "user.login",
  target: { type: "user", id: "usr_42" },
  outcome: "success",
});
```

Any other language can send events over HTTP. Each request carries 1 to 100 events; `event_id` must be a UUID you generate once per event and reuse when you retry, so a retry is never stored twice.

```bash
curl -sS -X POST https://audit.example.com/v1/events \
  -H "Authorization: Bearer $CATENA_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"events":[{
    "event_id":"'"$(uuidgen | tr A-Z a-z)"'",
    "occurred_at":"'"$(date -u +%Y-%m-%dT%H:%M:%SZ)"'",
    "actor":{"type":"user","id":"user_42"},
    "action":"user.login",
    "target":{"type":"session","id":"sess_1"},
    "outcome":"success"}]}'
```

The full API is described in `api/openapi.yaml` in the Catena repository.

## Prompt for your AI coding assistant

Paste this into Claude Code, Cursor or similar:

````text
Add audit logging to this Next.js app with Catena Audit (@mikekomari/catena).

Context
- Catena stores a permanent, tamper-evident record of important actions. Events cannot be edited or deleted later.
- Catena endpoint: https://audit.example.com
- The API key comes from the environment variable CATENA_API_KEY and must stay on the server.

Steps
1. Run: npm install @mikekomari/catena server-only
2. Create lib/audit.ts with exactly this content (adjust the import path alias if the project does not use "@/"):

```ts
import "server-only";
import { after } from "next/server";
import { createAuditClient, type AuditClient, type AuditEventInput } from "@mikekomari/catena";

let client: AuditClient | null | undefined;

// Created on first use, not at import: `next build` loads this file without your secrets.
function getClient(): AuditClient | null {
  if (client !== undefined) return client;
  try {
    client = createAuditClient({
      apiKey: process.env.CATENA_API_KEY ?? "",
      endpoint: process.env.CATENA_ENDPOINT ?? "",
      onDrop: (event, reason) => console.error(`[audit] dropped ${event.action}: ${reason}`),
    });
  } catch (err) {
    console.error(`[audit] disabled: ${(err as Error).message}`);
    client = null;
  }
  return client;
}

/** Record an audit event. Never throws; sends after the response, so it adds no latency. */
export function recordAudit(event: AuditEventInput): void {
  const audit = getClient();
  if (!audit) return;
  audit.record(event);
  // On Vercel the function freezes once the response is sent; after() keeps it
  // alive until the events are delivered.
  after(() => audit.flush({ timeoutMs: 5000 }));
}

/** Request context for an event: caller IP, user agent and Vercel request id. */
export function auditContext(headers: Headers) {
  return {
    ip: headers.get("x-forwarded-for")?.split(",")[0]?.trim() || undefined,
    user_agent: headers.get("user-agent") || undefined,
    request_id: headers.get("x-vercel-id") || undefined,
  };
}
```

3. Add to .env.example (no real values):
CATENA_ENDPOINT=https://audit.example.com
CATENA_API_KEY=
Make sure .env.local is git-ignored. Do not write a real key into any file.

4. Find where these actions happen in this codebase and call recordAudit right after each one succeeds or fails. Only add events for actions that exist here:
- user.signup: An account is created
- user.login: Every sign-in attempt, success and failure
- user.logout: A user signs out
- user.password_change: Password changed or reset
- user.mfa_enable / user.mfa_disable: Two-factor turned on or off
- user.email_change: Sign-in email changed
- user.delete: An account is deleted
- member.invite / member.role_change / member.remove: Who can access what changes
- settings.update: A setting that matters changes (billing email, security options)
- billing.plan_change: Plan, seats or payment method changes
- data.export: Someone downloads data in bulk
- <thing>.delete: Anything important is deleted, e.g. `invoice.delete`
- admin.impersonate: Staff act as a customer
Record failed sign-ins with outcome "failure" and metadata { reason: "<short_code>" }.

Event shape
recordAudit({
  actor: { type: "user" | "service" | "agent", id: "<our id for who did it>", display?: "<readable name>" },
  action: "<noun.verb, lower case, e.g. invoice.delete>",
  target: { type: "<kind of thing>", id: "<its id>", display?: "<readable name>" },
  outcome: "success" | "failure",
  context: auditContext(<request headers>),   // optional
  metadata: { ... },                            // optional, small, at most 8 KB
});

Rules
- Call recordAudit only from server code: server actions, route handlers, server components. Never from a "use client" file.
- Do not use the Edge runtime for routes that record events.
- Never put passwords, tokens, API keys, session ids, one-time codes, card or bank numbers, or document contents in an event.
- Use our own ids in id fields; emails only in display.
- Do not record page views or ordinary reads.
- Do not change existing behaviour: audit logging must never block or fail a request.

When done, list every action you instrumented with its file, and remind me to set CATENA_API_KEY and CATENA_ENDPOINT in Vercel for Production (ctn_live_ key) and Preview/Development (ctn_test_ key).
````
