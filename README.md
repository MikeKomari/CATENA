# Catena Audit

Catena Audit is a self-hosted audit log service. App owners register their apps, the apps send audit events ("who did what, to what, when") to one API, and owners browse and verify every event in one dashboard. Each event is linked to the previous one by a hash, per app environment, so any edit to stored records is detectable. "Catena" is Latin for *chain*. First clients: CHROMIQ and LEXI.

## Architecture at a glance

```mermaid
flowchart LR
  owner([App owner]) -- "manage apps and keys, view and verify events (HTTPS, browser)" --> catena
  app[Client app<br/>CHROMIQ, LEXI, ...] -- "push audit events (HTTPS POST /v1/events, API key)" --> catena
  catena[["Catena Audit<br/>tamper-evident audit log"]] -- "sign-in (OAuth 2.0)" --> github[GitHub]
  prom[Prometheus] -- "scrape (GET /metrics)" --> catena
```

Legend: the double-bordered box is this system; everything else is outside it. Detailed PlantUML diagrams live in [docs/architecture](docs/architecture/).

## Quick start

Needs Docker (with Compose) and, for the demos, Node.js 20+.

```bash
make up
```

The first run creates `.env` with random passwords and a local-only dev sign-in, builds the images and starts everything. Open http://localhost:3000, click **Add app**, store the key, run the snippet, and the page turns green when the first event arrives.

```bash
make demo
```

```bash
make tamper-demo
```

`make demo` creates an app and sends four events with the [SDK](sdk/ts/README.md). `make tamper-demo` edits one stored event directly in the database and shows verify naming the broken `seq`. Production on a VM with an existing PostgreSQL: see [Deploy to the VM](docs/runbook.md#deploy-to-the-vm-production). `make help` lists every target; `make down` stops the stack and `make clean` also deletes its data.

Sending events from your own Node.js backend:

```ts
import { createAuditClient, flushOnShutdown } from "@mikekomari/catena";

const audit = createAuditClient({ apiKey: process.env.CATENA_API_KEY!, endpoint: "http://localhost:8080" });
flushOnShutdown(audit);
audit.record({ actor: { type: "user", id: "usr_42" }, action: "user.login", target: { type: "user", id: "usr_42" }, outcome: "success" });
```

## Docs

| Doc | What it answers |
|---|---|
| [Integrate](docs/integrate.md) | How to add Catena to your app (Next.js on Vercel), with a prompt for AI coding assistants |
| [PRD](docs/PRD.md) | What we're building and why |
| [TSD](docs/TSD.md) | How it's built |
| [ADRs](docs/adr/README.md) | Why we chose X over Y |
| [Failure modes](docs/failure-modes.md) | What breaks and what happens then |
| [Runbook](docs/runbook.md) | What to do when it breaks |
| [Diagrams](docs/architecture/) | L0, L1, sequence diagrams, ERD (PlantUML) |

## Status

v1 is built: ingest with idempotency, per-environment hash chain and verify, apps, environments and keys, GitHub sign-in (plus a dev-only token), the dashboard with onboarding, events and keys, the Node SDK, the Docker Compose stack and CI.

v2 (branch `feat/v2`, [ADR 0011](docs/adr/0011-signed-checkpoints-and-offline-verify.md) accepted): Ed25519-signed checkpoints (hourly and on demand), event export as NDJSON (verifiable) and CSV (filtered), and `catena-verify`, an offline verifier that catches a full chain rewrite by someone with root on the VM. Optionally every checkpoint is committed to a private GitHub repository ([ADR 0012](docs/adr/0012-publish-checkpoints-to-github.md)), and security alerts go to a Slack or Discord channel ([ADR 0013](docs/adr/0013-alert-webhook.md)), including when a live app stops sending events ([ADR 0014](docs/adr/0014-silence-alert.md)).

| Area | Where |
|---|---|
| API contract | [api/openapi.yaml](api/openapi.yaml) |
| API and migrations (Go) | `cmd/`, `internal/`, `db/` |
| Dashboard (Next.js) | `web/` |
| Offline verifier | `cmd/catena-verify/` |
| SDK and example | `sdk/ts/`, `examples/node-sample/` |
| Stack and CI | `deploy/`, `scripts/`, `Makefile`, `.github/workflows/ci.yml` |

Not built yet: crypto-shredding, an outbox SDK (so events queued in an app that crashes are lost), a Go SDK, roles beyond Owner, invites, live streaming, and multi-instance rate limiting. See the [PRD](docs/PRD.md) scope.
