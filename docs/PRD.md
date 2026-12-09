# Catena Audit: Product Requirements (v1)

Catena Audit is a self-hosted service that keeps a trustworthy record of who did what in your apps. App owners register an app, the app sends audit events ("user 42 deleted invoice 7") to one API, and the owner can browse those events and prove none were changed or removed. "Catena" is Latin for *chain*: every record is linked to the one before it by a hash, so any edit breaks the chain.

## Problem

CHROMIQ and LEXI each need an audit trail. Building one per app duplicates work, and an audit trail stored in the same database as the app can be quietly edited by anyone with database access. General log pipelines (see [ADR 0002](adr/0002-dedicated-audit-pipeline.md)) may drop data and cannot prove integrity.

## Users

| User | Need |
|---|---|
| App owner (developer) | Register an app in minutes, get a key, send events, look them up later, prove they are intact. |
| Client app (machine) | Send events with one call that never slows or breaks its own requests. |
| Operator (self-hoster, same person in v1) | Run the stack with `make up`, watch health and metrics, recover from failures. |

## Goals and success metrics

| Goal | Metric | Target |
|---|---|---|
| Effortless onboarding | Time from first sign-in to first event received, for a new app | **Under 5 minutes** (measured from the `user.signed_in` self-audit event to the environment's `first_event_at`) |
| Limited blast radius of a leaked key | What a stolen key can do | Write events to one environment only; no reads; revocable in one click |
| Tamper evidence | Verify detects a direct database edit | 100% of tampered rows in the tamper test; reports the exact `seq` |
| No silent loss at the API | Accepted events lost by the server | 0 (an event acknowledged `created` is committed) |
| Ingest latency | p95 of `catena_ingest_duration_seconds` | OPEN QUESTION: owner to set. Measured baseline: p95 40 ms per 100-event batch, one writer, local stack (see TSD) |
| Volume | Events per day across CHROMIQ and LEXI | OPEN QUESTION: expected events/day and peak events/second per app |

## Scope

**In scope (v1):** GitHub sign-in, one workspace per user, apps and environments, API keys (create, list, revoke, max 2 active), batch ingest with idempotency, per-environment hash chain, chain verification, event search with filters, onboarding wizard with key reveal, setup snippet, test event and "waiting for first event" screen, TypeScript SDK, example app, self-audit of sign-in / app / key actions, Prometheus metrics, Docker Compose, CI.

**Out of scope (do not build in v1):**
- Signed checkpoints (publishing chain heads externally)
- Crypto-shredding of personal data
- AI-agent delegation fields (`on_behalf_of`, `authorization_ref`); the schema stays extensible for them
- Transactional outbox SDK
- Go SDK
- Roles beyond Owner
- Member invites
- PostgreSQL row-level security
- CSV export and streaming to security tools
- Server-sent events
- Multi-instance rate limiting
- SDK heartbeats

## Requirements

| ID | Requirement | Priority |
|---|---|---|
| R-01 | Sign in with GitHub; the first sign-in creates a workspace with the user as Owner. | Must |
| R-02 | Local development can skip GitHub sign-in with a static dev session token ([ADR 0009](adr/0009-static-dev-session-token.md)). | Must |
| R-03 | Create an app with a first environment (default `prod`, kind `live`) and its first key in one step. | Must |
| R-04 | Add more environments to an app (`name`, `kind` = `live` or `test`). Each has its own chain and keys. | Must |
| R-05 | Show a new key in full exactly once, with copy and "I've stored this key" confirmation. | Must |
| R-06 | Keys are write-only, hashed, prefixed `ctn_live_`/`ctn_test_`, max 2 active per environment, revocable. | Must |
| R-07 | Ingest 1-100 events per request with a status per event (`created`, `duplicate`, error). | Must |
| R-08 | Same `event_id` + same body returns the original record; different body is a conflict (409). | Must |
| R-09 | Every stored event is hash-chained per environment; verify reports `ok` or the first broken `seq` and why. | Must |
| R-10 | Events are append-only: the API's database role cannot update or delete them, and a trigger blocks it for everyone. | Must |
| R-11 | Event list with filters (actor, action, target type/id, outcome, time range), cursor pagination, detail view with `seq` and hash. | Must |
| R-12 | Setup snippet (SDK and curl), "Send test event", and a status screen that turns green on the first event. | Must |
| R-13 | Rate limit per key, `429` with `Retry-After`. | Must |
| R-14 | Self-audit: sign-in, app creation, key creation and key revocation are recorded through the same chain code, in a per-workspace system app `catena-audit` / `prod`. | Must |
| R-15 | TypeScript SDK: non-blocking `record()`, batching, retries with backoff, bounded queue with `onDrop`, `flush()`. Refuses to run in a browser. | Must |
| R-16 | Cross-workspace access returns `404`. | Must |
| R-17 | `/healthz`, `/readyz`, `/metrics` with the named metrics. | Must |
| R-18 | `make up`, `make demo`, `make tamper-demo` work on a clean machine with Docker. | Must |

## Acceptance criteria

1. `make up` on a clean machine starts PostgreSQL, the API and the dashboard.
2. Sign in, add an app, copy the key and snippet, run the example, and see "First event received" turn green within 5 minutes.
3. Events appear in the dashboard and each filter narrows the list correctly.
4. "Verify chain" reports ok; after `make tamper-demo` it reports the exact broken `seq`.
5. All tests and linters pass in CI (Go vet, golangci-lint, `go test -race`, govulncheck, gitleaks, OpenAPI lint, web typecheck and lint, SDK tests).
6. The docs match the code.

## Release plan

| Phase | Delivers | Gate | State |
|---|---|---|---|
| 0 | Design docs (this set) | Owner approval | Done |
| 1 | `api/openapi.yaml`, linted | Owner approval | Done |
| 2 | Migrations, roles, keys, ingest, chain, rate limit, self-audit, metrics, tests | Tests green | Done |
| 3 | Sessions (dev token first, GitHub OAuth last), dashboard API, tests | Tests green | Done |
| 4 | Dashboard screens | Manual walkthrough | Done |
| 5 | SDK and example app | SDK tests green | Done |
| 6 | Compose, CI, demos, docs refresh, final report | Owner approval | Built; awaiting owner review |

## v2 (accepted, branch `feat/v2`)

The owner asked for v2 features on 2026-12-09. Each comes from the v1 out-of-scope list above.

| ID | Requirement | Priority |
|---|---|---|
| R-19 | Signed checkpoints: the API signs "environment E had seq N with head hash H at time T" with Ed25519, hourly and on demand, after verifying the events since the previous checkpoint ([ADR 0011](adr/0011-signed-checkpoints-and-offline-verify.md)). | Must |
| R-20 | Export: every event of an environment as NDJSON (with hashes, `seq` order), or a filtered CSV whose cells cannot run as spreadsheet formulas. | Must |
| R-21 | Offline verifier `catena-verify`: recomputes the chain from an NDJSON export and checks saved checkpoints against it, with no access to the server. | Must |
| R-22 | Dashboard: export buttons on the events page; a checkpoints page with "Create checkpoint", download and the public key. | Must |
| R-23 | Optional automatic copy of every checkpoint and the public key to a private GitHub repository, with retries and no overwrites ([ADR 0012](adr/0012-publish-checkpoints-to-github.md)). `catena-verify` accepts a clone of that repository. | Should |
| R-24 | Optional security alerts to a Slack or Discord webhook for a broken chain, a conflicting published checkpoint and failing publishing, without event contents ([ADR 0013](adr/0013-alert-webhook.md)). | Should |
| R-25 | Optional alert when a live environment that used to send events has been silent longer than a threshold (default 48 h) ([ADR 0014](adr/0014-silence-alert.md), proposed). | Should |

Acceptance: after `make tamper-demo`-style tampering that also recomputes every later hash (so server-side verify says `ok`), `catena-verify` with a checkpoint taken before the tampering reports the change.

Status: built on `feat/v2`; `make rewrite-demo` shows the acceptance and runs in CI. ADR 0011 accepted by the owner on 2026-12-09.

## Open questions

1. **Volume:** expected events per day and peak events per second for CHROMIQ and LEXI. Drives the rate-limit defaults and whether the per-environment serialized chain ([ADR 0003](adr/0003-postgres-with-own-hash-chain.md)) is enough.
2. Resolved: v1 keeps every event forever (deleting would break the chain). Self-audit events live in a per-workspace system app (see the TSD).
