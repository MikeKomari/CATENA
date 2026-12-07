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

Not runnable yet: the repo is in **Phase 0 (design)**. Once Phase 6 lands:

```bash
cp .env.example .env
make up
```

## Docs

| Doc | What it answers |
|---|---|
| [PRD](docs/PRD.md) | What we're building and why |
| [TSD](docs/TSD.md) | How it's built |
| [ADRs](docs/adr/README.md) | Why we chose X over Y |
| [Failure modes](docs/failure-modes.md) | What breaks and what happens then |
| [Runbook](docs/runbook.md) | What to do when it breaks |
| [Diagrams](docs/architecture/) | L0, L1, sequence diagrams, ERD (PlantUML) |

## Status

| Phase | State |
|---|---|
| 0. Design docs | Done, awaiting approval |
| 1. API contract | Planned |
| 2. Core backend (ingest, chain, keys) | Planned |
| 3. Auth and dashboard API | Planned |
| 4. Dashboard | Planned |
| 5. SDK and example | Planned |
| 6. Delivery and verification | Planned |
