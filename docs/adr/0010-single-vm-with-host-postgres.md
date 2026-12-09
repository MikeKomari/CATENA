# 0010. Production runs on the owner's VM, using its PostgreSQL 16, behind Caddy

- **Status:** Accepted
- **Date:** 2026-12-09

## Context
CHROMIQ and LEXI run on Vercel, so Catena must be reachable over public HTTPS. The owner already has a VM with Docker and a PostgreSQL 16 server, and chose to host Catena there and use that database. The test suite passes on PostgreSQL 16.16 and 17. Expected volume is still unknown (PRD open question 1); the measured baseline is about 2,000 events/s per key under the default rate limit.

## Decision
We chose **Docker Compose on the VM with host networking, the existing PostgreSQL 16, and Caddy for TLS on one domain** (`deploy/docker-compose.prod.yml`) over a second, bundled PostgreSQL container or Docker bridge networking.

- `api` and `web` listen on `127.0.0.1` only; Caddy is the only public listener (80/443) and obtains the certificate automatically.
- Caddy sends `POST /v1/events` straight to `api` (apps call the API directly, as ADR 0008 states) and everything else to `web`. `/healthz`, `/readyz` and `/metrics` are not reachable from outside.
- `migrate` creates the `catena` database and its two roles on the first run with a superuser URL, which is then removed from `.env.prod`.

## Alternatives considered
| Option | Why not |
|---|---|
| Bundled PostgreSQL container (as in local development) | A second database server on the same VM: two things to back up, patch and size. |
| Docker bridge networking to the host's PostgreSQL | PostgreSQL would have to listen on the Docker bridge and `pg_hba.conf` be opened to it, a riskier change on a server other apps may use. |
| Managed platform (Fly.io, Render) with managed PostgreSQL | New vendor and cost; the owner already runs a VM. |

## Consequences
- Good: no change to the existing PostgreSQL configuration; containers reach it at `127.0.0.1:5432` like any local program.
- Good: one domain and one certificate; ingest still skips the dashboard hop.
- Bad: one VM is a single point of failure for both Catena and anything else on it. SDKs queue and retry during short outages.
- Accepted risk: accepting that containers share the host's network namespace (no Docker network isolation) because they are hardened (non-root, read-only, no capabilities) and bind only to `127.0.0.1`, and only Caddy is public.
- Accepted risk: accepting that Catena shares a PostgreSQL server with other workloads, so a heavy query elsewhere can slow ingest and a database outage stops both, because a second server costs more to run than v1 volume justifies.
- Accepted risk: accepting a superuser password in `.env.prod` during the first deploy because it is removed right after and the file is `chmod 600`.
