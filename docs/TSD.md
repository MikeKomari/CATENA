# Catena Audit: Technical Design (v1)

This document explains how Catena Audit is built. Apps send audit events to a Go API, which stores each one in PostgreSQL and links it to the previous event with a SHA-256 hash, separately for every app environment. A Next.js dashboard lets the app owner create apps and keys, browse events and re-check the hashes. The product side is in the [PRD](PRD.md); the reasons behind each choice are in the [ADRs](adr/README.md).

Status: **v1 implemented** (2026-12-07). Numbers below were measured once on a local Docker Compose stack; treat them as a baseline, not a guarantee.

## Scope and non-goals

In scope: everything in the PRD's v1 scope. Non-goals: everything in the PRD's out-of-scope list. The design keeps two doors open without building them: delegation fields on events (new optional, hashed fields), and HMAC request signing ([ADR 0006](adr/0006-tls-only-no-hmac-in-v1.md)).

## Architecture

- **L0, context** ([L0-context.puml](architecture/L0-context.puml)): owners use the dashboard; client apps push events; GitHub handles sign-in; Prometheus scrapes metrics.
- **L1, containers** ([L1-containers.puml](architecture/L1-containers.puml)): `web` (Next.js, port 3000) proxies `/v1/*` and `/auth/*` to `api` (Go, port 8080) on the same origin ([ADR 0008](adr/0008-same-origin-dashboard-proxy.md)). Client apps call `api` directly for ingest (`PUBLIC_API_URL`, shown in the setup snippets). Compose publishes `api` on `127.0.0.1:8080` only; a real deployment puts a TLS reverse proxy in front. The dashboard origin also forwards `/v1/events`, so a single-origin setup works too, at about +8 ms p50 per batch (measured below). `migrate` is a separate one-shot binary that creates the database roles and applies schema changes before `api` starts.

The forwarding is done by `web/src/proxy.ts` (Next.js 16's renamed middleware) with `NextResponse.rewrite`, reading `API_INTERNAL_URL` at runtime. This is the mechanism ADR 0008 chose (Next.js forwarding `/v1/*` and `/auth/*`), placed in the proxy file instead of `next.config` rewrites so the API address is not baked in at build time. One PostgreSQL 17 database holds all data.

The API is a modular monolith: one process, with packages separated by responsibility and dependencies pointing inward (HTTP handlers → use cases → storage).

## Components

| Name | Responsibility | Tech | Path |
|---|---|---|---|
| Contract | Every endpoint, schema and error | OpenAPI 3.1 | `api/openapi.yaml` |
| API server | HTTP routing, middleware, handlers | Go, chi | `cmd/api` |
| Migrator | Applies migrations; never starts the server | Go, golang-migrate | `cmd/migrate`, `db/migrations` |
| Config | Reads and validates env vars; refuses unsafe combos | Go | `internal/config` |
| Auth | GitHub OAuth, sessions, dev token, Origin check, key auth middleware | Go | `internal/auth` |
| Keys | Key generation, hashing, create/list/revoke rules | Go | `internal/keys` |
| Ingest | Strict decode, validation, batch handling | Go | `internal/ingest` |
| Chain | Canonical JSON, hashing, append under lock, verify | Go, `gowebpki/jcs` | `internal/chain` |
| Query | Event search, status, workspace scoping | Go, sqlc | `internal/query` |
| Checkpoints | Sign and store chain heads (Ed25519), hourly loop, incremental verify before signing ([ADR 0011](adr/0011-signed-checkpoints-and-offline-verify.md)); publish them to a private GitHub repository ([ADR 0012](adr/0012-publish-checkpoints-to-github.md)) | Go, `crypto/ed25519`, GitHub contents API | `internal/checkpoint` |
| Export | Streams events as NDJSON (full, verifiable) or CSV (filtered, spreadsheet-safe) | Go | `internal/export` |
| Offline verifier | Recomputes the chain from an export and checks saved checkpoints, on the owner's machine | Go CLI | `cmd/catena-verify`, `internal/offline` |
| Rate limit | Token bucket per key, in memory | Go, `x/time/rate` | `internal/ratelimit` |
| Manage | App, environment and key changes, test event, self-audit | Go | `internal/manage`, `internal/account`, `internal/audit` |
| HTTP layer | Router, handlers, problem responses, metrics | Go, chi, Prometheus client | `internal/httpapi`, `internal/httpx`, `internal/metrics` |
| DB platform | pgx pool, transactions, sqlc output | Go, pgx v5, sqlc | `internal/platform/db`, `db/queries` |
| Dashboard | Screens, same-origin proxy, dev cookie injection | Next.js App Router, TypeScript | `web/` |
| Integration guide | One source for the `/docs` page, the setup-screen tabs (AI prompt, Next.js, Node.js, curl), `/llms.txt` for AI assistants, and the generated `docs/integrate.md` (CI fails if it drifts) | TypeScript | `web/src/lib/integration.ts` |
| SDK | Batching, retry, bounded queue client (`@mikekomari/catena`), no runtime dependencies | TypeScript (Node 20+ only) | `sdk/ts` |
| Example | Sends realistic events with the SDK | Node | `examples/node-sample` |
| Deploy | Compose stack, Dockerfiles, env bootstrap, demos | Docker Compose, Make, Bash | `deploy/`, `scripts/`, `Makefile` |
| CI | Lint, tests, secret scan, end-to-end | GitHub Actions | `.github/workflows/ci.yml` |

## Data model

See [erd.puml](architecture/erd.puml). Key rules:

- **Tenancy:** user → workspace (via `workspace_members`, role `owner`) → apps → environments → keys and events. Every dashboard query joins up to `workspace_members` for the signed-in user; a miss returns `404`, never `403`.
- **Events** are stored with actor and target split into columns (`actor_type`, `actor_id`, `target_type`, `target_id`, ...) so filters use indexes; `context` and `metadata` are `jsonb`. Primary key `(environment_id, seq)`; unique `(environment_id, event_id)`.
- **Indexes for filters:** `(environment_id, actor_id, seq)`, `(environment_id, action, seq)`, `(environment_id, target_type, target_id, seq)`, `(environment_id, occurred_at)`. Outcome is low-cardinality and filtered in the scan.
- **Database roles:**

| Role | Used by | Rights on `events` | Other tables |
|---|---|---|---|
| `postgres` (superuser) | `migrate bootstrap` (creates the two roles below); tamper demo and tests | All (trigger still fires; tamper demo disables it explicitly) | All |
| `catena_owner` | `migrate` | Owner (DDL) | Owner |
| `catena_app` | `api` (ingest and dashboard) | `INSERT`, `SELECT` only | `SELECT`/`INSERT`/`UPDATE` as needed; `DELETE` only on `sessions` |

- **Checkpoints** (`checkpoints`): one row per signed head; unique `(environment_id, seq, key_id)`, so asking twice for the same head returns the existing row. The same append-only grants and trigger as `events` apply.
  One runtime role serves both ingest and dashboard: neither needs to change an event, so splitting pools buys nothing. A `BEFORE UPDATE OR DELETE` trigger on `events` raises an error for every role, as a second layer.

## API contract

`api/openapi.yaml` (OpenAPI 3.1, 25 operations) is the source of truth; every handler was written after its entry. Lint: `make lint-api` (Redocly; deliberate exceptions in `.redocly.lint-ignore.yaml`). Errors use `application/problem+json` (RFC 9457) with `urn:catena:problem:*` types. Lists use opaque cursor pagination (`cursor`, `limit` 1-200, response `next_cursor`): apps, environments and keys newest first; events by `seq`, newest first.

**Authentication split** (enforced by router groups, not by checks inside handlers):

| Route group | Accepts | Rejects |
|---|---|---|
| `POST /v1/events` | `Authorization: Bearer ctn_...` | Session cookies are ignored |
| All other `/v1/*` | `catena_session` cookie | Any request with an `Authorization` header → `401`, so a key never reaches dashboard endpoints |
| `/auth/*` | none / OAuth state cookie | |
| `/healthz`, `/readyz`, `/metrics` | none | Served on the API port only, not proxied by `web` |

## Key flows

### Onboarding ([seq-onboarding.puml](architecture/seq-onboarding.puml))

`POST /v1/apps` creates the app, its first environment, the environment's `chain_heads` row (seq 0, 32 zero bytes) and the first key in **one transaction**, and returns the full key once. The dashboard then shows the key, the snippet, and polls `/status` every 2 seconds.

### Ingest ([seq-ingest.puml](architecture/seq-ingest.puml))

1. Body limit: 3.5 MB per request, so the largest valid batch (100 events × 32 KB = 3.2 MB plus the envelope) always fits. Over the limit → `413`.
2. Key lookup by `SHA-256(key)` among non-revoked keys; no cache, so revocation is immediate. Unknown or revoked → `401`.
3. Token bucket per key → `429` with `Retry-After` in seconds.
4. Strict JSON decode (unknown fields rejected), then validation per event. Invalid events get a per-event error and are not stored; valid events in the same batch continue.
5. Normalisation before hashing: `occurred_at` truncated to microseconds and stored in UTC (PostgreSQL precision); strings must be valid UTF-8 without NUL (PostgreSQL `jsonb` rejects `\u0000`).
6. One transaction per batch: lock `chain_heads` for the environment, then for each event check `(environment_id, event_id)`:
   - not found → assign `seq`, compute hash, insert → `created`;
   - found with equal `request_hash` → `duplicate` with the original `seq`;
   - found with different `request_hash` → `conflict` (see open question 2 for the HTTP shape).
   Duplicates inside the same batch are handled the same way.
7. Update `chain_heads`, commit. Any database error rolls back the whole batch and returns `503`; the SDK retries and idempotency prevents double writes.
8. `api_keys.last_used_at` is updated at most once a minute per key, outside the chain transaction, to avoid a write on every request.

`request_hash` is `SHA-256(JCS(normalised client event))`: the fields the client sent, after normalisation, excluding server fields. It decides "same body" for idempotency.

### Hash chain

- `record` = JSON object with `environment_id`, `seq`, `event_id`, `occurred_at`, `received_at`, `actor`, `action`, `target`, `outcome`, `context`, `metadata`. Optional fields that are absent are **omitted**, not `null`; empty strings are rejected at validation, so "absent" has one representation.
- Timestamps are formatted as `YYYY-MM-DDTHH:MM:SS.ffffffZ` (always 6 fractional digits, UTC) so the string is identical whether computed at ingest or rebuilt from the database.
- `hash = SHA-256(prev_hash_bytes || JCS(record))`, with JCS = RFC 8785 via `github.com/gowebpki/jcs`. Genesis `prev_hash` = 32 zero bytes.
- Round-trip risk: `metadata` goes into `jsonb` and comes back re-serialised (key order, whitespace, number text may differ). JCS sorts keys and normalises numbers to IEEE-754 doubles, so both sides produce the same bytes. `metadata` is stored in its JCS form, and integration tests ingest tricky metadata (unicode, escapes, large and fractional numbers, nested objects), read it back and verify. Duplicate keys and NUL characters are rejected at decode.
- Self-audit and dashboard test events use the same `chain.Append` function as HTTP ingest (internal call). Self-audit events go to the workspace's own system app (`catena-audit` / `prod`), created together with the workspace.

### Verify ([seq-verify.puml](architecture/seq-verify.puml))

Runs in one `REPEATABLE READ` read-only transaction, so concurrent ingest cannot cause a false `head_mismatch`. Walks the environment's events by `seq` in pages of 1000, checking seq continuity, `prev_hash` linkage and the recomputed hash, then compares the last event with `chain_heads`. Returns `{ok: true, checked, head_hash}` or `{ok: false, broken_seq, reason}` with reason `gap`, `prev_hash_mismatch`, `hash_mismatch` or `head_mismatch`.

**Limit:** full scan, O(n) per call: measured 4.6 s for 160,000 events (about 2.8 s per 100k). The API's 60 s write timeout therefore caps a synchronous verify at roughly 2 million events per environment. Accepting a full-scan synchronous verify in v1 because CHROMIQ and LEXI are far below that; signed checkpoints or an async verify job are the later fix.

### Checkpoints and export (v2, [ADR 0011](adr/0011-signed-checkpoints-and-offline-verify.md))

- **Signed bytes:** `"catena-checkpoint-v1\n"` followed by the JCS form of `{version: 1, environment_id, seq, head_hash (hex), issued_at, key_id}`. `issued_at` is truncated to microseconds so it survives a database round trip. `key_id` = first 16 hex characters of SHA-256 of the public key.
- **Key:** `CHECKPOINT_SIGNING_KEY` = base64 of a 32-byte Ed25519 seed. Unset: checkpoint endpoints answer `503` and the loop does not start. A malformed value stops the API at startup without echoing the value.
- **Create** (`POST …/checkpoints`, and every `CHECKPOINT_INTERVAL`, default 1 h, for environments whose head moved): in one `REPEATABLE READ` read-only transaction, re-reads the newest checkpoint's event and checks its hash is unchanged, then verifies only the events after it (`VerifyFrom`). A broken chain is never signed: `409` with the broken `seq`. Head unchanged: `200` with the existing checkpoint; new: `201`. Metric: `catena_checkpoints_total{result}`.
- **Export** (`GET …/events/export`): `format=ndjson` streams every event in `seq` order with `prev_hash` and `hash` (filters are refused with `400`, so the file is always verifiable); `format=csv` accepts the event filters and prefixes `'` to cells starting with `=`, `+`, `-`, `@`, tab or CR (formula injection). Both read one `REPEATABLE READ` snapshot in pages of 1,000 and extend the write deadline per page, so a large export is not cut by the 60 s timeout. A failure mid-stream ends the response early; `catena-verify` then reports a short or broken file rather than a silent pass.
- **Publishing** ([ADR 0012](adr/0012-publish-checkpoints-to-github.md), optional): with `CHECKPOINT_PUBLISH_REPO` and `CHECKPOINT_PUBLISH_TOKEN` set, the API commits `keys/<key_id>.pub` once and `checkpoints/<environment_id>/<seq, 12 digits>-<key_id>.json` for every checkpoint, through `PUT /repos/{repo}/contents/{path}`. It runs at startup, right after an on-demand checkpoint, and on every interval tick, at most 200 files per run. `checkpoint_publications` (append-only) records what reached the target, so a failure retries next run and nothing is sent twice. GitHub's 422 for an existing file triggers a read-back: same bytes count as published; different bytes are a `conflict`, logged at error level and never overwritten. Metric: `catena_checkpoint_publish_total{result}` (`published`, `conflict`, `error`). The token is never logged; `GitHub.String()` hides it.
- **Offline verify:** `catena-verify -export events.ndjson -checkpoint cp.json -public-key <base64>` recomputes every hash from genesis with the same `internal/chain` code, then checks each checkpoint's signature, environment and the hash at its `seq`. `-checkpoint` also takes a folder (such as a clone of the publish repository); from a folder only checkpoints for the export's environment and the given key are checked. Exit 0 ok, 1 tampering or bad signature, 2 usage or unreadable input.

### Keys

- Generation: 32 bytes from `crypto/rand`, base62-encoded and left-padded to 43 characters, prefixed by kind: `ctn_live_` + 43 chars = 52 characters.
- Create: locks the environment row, counts active keys, rejects a third with `409`. Keys cannot be created for the system app.
- Revoke: sets `revoked_at`; idempotent (revoking twice returns the same key). Self-audited.

### Dashboard test event and status

`POST /v1/environments/{id}/test-event` appends an event with actor `{type: service, id: "catena-dashboard"}`, action `catena.test_event`, target `{type: environment, id: <env id>}`, through the chain code. `/status` returns `first_event_at`, `last_event_at` and `event_count`, counting all events, plus `first_app_event_at`, which ignores dashboard test events. The waiting screen uses it to show "Test event received" separately from "First event from your app".

### Sessions

- Session token: 32 random bytes, sent as cookie `catena_session`; only `SHA-256(token)` is stored. Absolute lifetime 7 days.
- Cookie: `HttpOnly`, `SameSite=Lax`, `Path=/`, `Secure` unless `PUBLIC_WEB_ORIGIN` is `http://localhost...`.
- State-changing requests (`POST`) on cookie routes must carry an `Origin` header equal to `PUBLIC_WEB_ORIGIN`, else `403`.
- OAuth: `state` is a random value in a short-lived HttpOnly cookie, compared on callback. Scope `read:user` only.
- Dev token ([ADR 0009](adr/0009-static-dev-session-token.md)): provisions a dev user via the same first-sign-in function.

## Non-functional requirements

| Area | Target | Status |
|---|---|---|
| Onboarding time | < 5 min sign-in to first event | Scripted browser run: 2.9 s from opening the dashboard to the green "first event" screen (a human copying the key takes longer) |
| Ingest latency | Baseline, no target set | One writer, 100-event batches: p50 27 ms, p95 40 ms direct to the API; p50 35 ms, p95 47 ms through the dashboard proxy |
| Throughput per environment | Baseline | 100,000 events in 48.5 s (2,063 events/s) with 4 writers on one key, capped by the default rate limit (20 requests/s × 100 events). Four writers on one environment: p50 97 ms, p95 144 ms per batch, because appends are serialized. OPEN QUESTION: the ceiling without the rate limit, measured with more keys and writers |
| Verify time | Baseline | 4.6 s for 160,000 events |
| Footprint | Baseline | Idle after the load test: api 12 MiB, web 63 MiB, postgres 181 MiB RAM. Images: api 41 MB, web 294 MB |
| Availability | Single instance; no HA in v1 | Accepted risk below |
| Event size | ≤ 32 KB per event, `metadata` ≤ 8 KB, ≤ 100 events/batch, ≤ 3.5 MB/request | Enforced |
| Clock skew | `occurred_at` up to 5 min in the future accepted | Enforced |

## Security

- Keys: write-only, hashed, shown once, scoped to one environment ([ADR 0004](adr/0004-api-key-per-environment.md), [ADR 0005](adr/0005-write-only-hashed-keys.md)). Never logged; gitleaks rule in `.gitleaks.toml`.
- Sessions: server-side, hashed tokens, Lax cookies, Origin check, no CORS ([ADR 0008](adr/0008-same-origin-dashboard-proxy.md)).
- Tenancy: every dashboard query scoped by workspace membership; cross-workspace → 404.
- Append-only enforced twice: role grants and a trigger.
- Input: strict schema, size limits at three levels (request, event, metadata).
- Secrets only via environment variables; `.env.example` holds placeholders.
- Containers: distroless, non-root, read-only root filesystem, all Linux capabilities dropped. PostgreSQL is not published to the host; the API port is bound to `127.0.0.1`.
- SDK refuses to load in a browser (a `browser` export that throws, plus a `window`/`document` check), because keys must stay on a backend.
- Secret scanning: gitleaks in CI with a custom rule for Catena keys.

## Observability

- **Logs:** structured JSON (`log/slog`), one line per request with method, route pattern (not the raw path, so ids stay out), status, duration and request id. The request id is also returned as `X-Request-Id` and inside problem responses. Never logged: keys, session tokens, event `metadata`. Gap: the access log does not carry the key id or workspace id yet.
- **Metrics** (`/metrics`): `catena_events_ingested_total{environment}`, `catena_events_rejected_total{reason}`, `catena_ingest_duration_seconds` (histogram), `catena_rate_limited_total`, `catena_chain_verify_failures_total`, `catena_checkpoints_total{result}` (`created`, `unchanged`, `chain_broken`, `error`), `catena_checkpoint_publish_total{result}` (`published`, `conflict`, `error`), `catena_alerts_total{result}`, plus Go runtime and process collectors. No pgx pool metrics yet.
- **Health:** `/healthz` (process up), `/readyz` (database ping within 2 s, else `503`). The API image has no shell or curl, so Compose probes it with `api healthcheck`, a subcommand that calls `/healthz`.
- **Alerts** ([ADR 0013](adr/0013-alert-webhook.md), optional): `ALERT_WEBHOOK_URL` (Slack or Discord incoming webhook; body `{"text", "content"}` with the same message). Sent for a broken chain (dashboard verify or checkpoint run, one shared key per environment and `seq`), a conflicting file in the checkpoint repository, and checkpoint publishing failing 3 runs in a row. De-duplicated in memory for 6 hours per key; delivered in the background with a 30 s budget and up to 3 attempts (4xx other than 429 is not retried). A silence check ([ADR 0014](adr/0014-silence-alert.md), `internal/monitor`) runs hourly and alerts once per silence for each live, non-system environment whose head event is older than `ALERT_SILENCE_AFTER` (default 48 h; 0 disables); it reads head events by primary key. Messages carry ids, `seq`, reason and a dashboard link, never event contents, keys or tokens; the URL is never logged. `api alert-test` (`make prod-alert-test`) sends a test message. Metric: `catena_alerts_total{result}` (`sent`, `failed`, `suppressed`). Without Prometheus, suggested rules for a later Alertmanager are in the [runbook](runbook.md#alerts).

## Deployment and environments

- Local and v1 target: Docker Compose (`deploy/docker-compose.yml`) with `postgres` (17-alpine), `migrate` (runs `migrate all` and exits), `api`, `web`. Each waits for the previous one to be healthy or finished. `make up` creates `.env` with random passwords on first run (`scripts/init-env.sh`), then builds and starts everything and waits for health.
- Images: multi-stage builds. `api` (contains both `api` and `migrate` binaries) runs on `distroless/static`; `web` runs Next.js standalone output on `distroless/nodejs22`.
- `make demo` creates an app, sends four events with the SDK example and checks verify returns ok. `make tamper-demo` edits one stored event as superuser and checks verify names its `seq`. `make rewrite-demo` saves a checkpoint, rewrites seq 3 as superuser and recomputes every later hash (`scripts/rewrite-chain`), checks that server verify is fooled and that `catena-verify` exits 1. CI runs all three as the end-to-end test.
- Config: environment variables (see `.env.example`). The API refuses to start if `DEV_SESSION_TOKEN` is set with `APP_ENV=production`, or if `GITHUB_CLIENT_ID`/`SECRET` are missing in production.
- Production ([ADR 0010](adr/0010-single-vm-with-host-postgres.md)): `deploy/docker-compose.prod.yml` on the owner's VM. `migrate`, `api` and `web` use the host network and the VM's existing PostgreSQL 16 at `127.0.0.1`; `api` and `web` bind to `127.0.0.1` only. Caddy (`deploy/Caddyfile`) terminates TLS for one domain, sends `/v1/events` straight to `api` and the rest to `web`; `/healthz`, `/readyz` and `/metrics` are not public. `make prod-env` writes `.env.prod` with random role passwords; `make prod-up` refuses placeholders. On first run `migrate` creates the `catena` database and roles with a superuser URL that is removed afterwards. Nightly backups: `scripts/backup.sh` from cron. Tested end to end against PostgreSQL 16.16, including backup and restore.
- TLS: Caddy in production (automatic certificates); none in local development.

## Rollback

- Application: redeploy the previous image tag; the API is stateless.
- Schema: migrations are forward-only in practice. Each migration has a `down` file, but `down` migrations that drop event data are never run in production. Migrations that change `events` must be additive (new nullable columns), so the previous API version keeps working.
- Hash format: any change to the canonical record is a new chain format version, never an in-place change, or every existing chain fails verification.

## Accepted risks

- Accepting per-instance rate limits because v1 runs one instance.
- Accepting serialized writes per environment because v1 volume is small ([ADR 0003](adr/0003-postgres-with-own-hash-chain.md)).
- Accepting a full-scan verify because chains are small in v1.
- Accepting event loss on app crash (in-memory SDK queue) because the outbox SDK is a later phase.
- Accepting a single API instance with no HA because v1 is self-hosted for two apps.
- Accepting that a superuser can rewrite a whole chain consistently between the last off-VM checkpoint and now, because checkpoints run hourly by default ([ADR 0011](adr/0011-signed-checkpoints-and-offline-verify.md)); events at or before a checkpoint the owner holds elsewhere are protected.
- Accepting in-memory alert de-duplication (a restart may repeat an alert once) and loss of an alert when the webhook is down for all 3 attempts, because one API instance runs and the condition is detected again on the next hourly run ([ADR 0013](adr/0013-alert-webhook.md)).
- Accepting that root on the VM can read `CHECKPOINT_PUBLISH_TOKEN` and add or change files in the checkpoint repository, because branch protection (no force pushes, no deletion) keeps git history intact and the token has no administration permission ([ADR 0012](adr/0012-publish-checkpoints-to-github.md)).
- Accepting that the checkpoint signing key lives on the VM, so root can sign forged new checkpoints, because copies already held off the VM still expose a rewrite of older events.
- Accepting a synchronous verify capped at roughly 2 million events per environment (60 s write timeout) because v1 chains are far smaller.

## Decisions

See the [ADR index](adr/README.md).

## Resolved design questions (2026-12-07)

| # | Question | Decision |
|---|---|---|
| 1 | Self-audit placement | One system app `catena-audit` with environment `prod` (kind `live`) **per workspace**, created with the workspace. It holds that workspace's sign-in, app, key-create and key-revoke events. Marked `is_system`; no keys can be created for it, so nothing outside the API can write to it. |
| 2 | Conflict response shape | `POST /v1/events` returns `200` whenever the key and envelope are valid. Each event gets a status: `created`, `duplicate`, `conflict` (carries a 409 problem object) or `invalid` (carries a 422 problem object). |
| 3 | Rate-limit defaults | 20 requests/second, burst 40, per key (`RATE_LIMIT_RPS`, `RATE_LIMIT_BURST`). Revisit once CHROMIQ/LEXI volume is known. |
| 4 | Test event vs first event | `/status` counts all events and also returns `first_app_event_at` (first event whose actor is not `catena-dashboard`), so the waiting screen can show "Test event received" separately from "First event from your app". |
| 5 | Go module path | Keep `github.com/mikekomari/catena-audit`; renaming the GitHub repo to `catena-audit` is the owner's call. |
| 6 | Retention and session lifetime | Events are kept forever in v1 (deleting would break the chain). Sessions last 7 days. |

## Open questions

1. Event volume for CHROMIQ and LEXI (PRD open question 1). It decides whether the 20 requests/s default and the synchronous verify are enough.
2. Ingest ceiling per environment without the rate limit (see Non-functional requirements).
3. Ingest latency target: the baseline above is measured, but no target is agreed.
