# Runbook

What to do when Catena Audit misbehaves. Status: **design** (Phase 0). Commands that depend on later phases are marked *(Phase N)*; this page is re-checked against the code in Phase 6. Placeholders look like `<env_id>`.

## Deploy

*(Phase 6)* From the repo root, with `.env` filled in from `.env.example`:

```bash
make up
```

`make up` builds the images, starts `postgres`, runs `migrate` to completion, then starts `api` and `web`. Confirm:

```bash
curl -fsS http://localhost:8080/readyz
```

## Roll back

1. Check out the previous release tag and rebuild: `git checkout <previous-tag>` then `make up`.
2. Do not run down-migrations that drop data. Migrations are additive, so the previous API version works against the newer schema.
3. Confirm with `curl -fsS http://localhost:8080/readyz` and a dashboard "Verify chain".

## Database down

- **Symptom:** `/readyz` returns 503; ingest returns 503.
- **Check:** `docker compose -f deploy/docker-compose.yml ps postgres` and `docker compose -f deploy/docker-compose.yml logs --tail=100 postgres`.
- **Fix:** `docker compose -f deploy/docker-compose.yml up -d postgres`; the API reconnects on its own (pgx pool).
- **Roll back if the fix fails:** restore from the latest backup (`pg_dump` output) into a fresh volume, then run "Verify chain" for each environment.
- **Escalate to:** owner (single operator in v1).

## Disk full

- **Symptom:** inserts fail with "No space left on device" in PostgreSQL logs.
- **Check:** `docker system df` and `docker compose -f deploy/docker-compose.yml exec postgres df -h /var/lib/postgresql/data`.
- **Fix:** free host disk or grow the volume. Never delete rows from `events`; it breaks the chain and the trigger blocks it.
- **Escalate to:** owner.

## Slow ingest

- **Symptom:** p95 of `catena_ingest_duration_seconds` rises.
- **Check:** `curl -s http://localhost:8080/metrics | grep catena_ingest_duration`; in psql, `SELECT pid, wait_event, query FROM pg_stat_activity WHERE datname = 'catena';` for lock waits on `chain_heads`.
- **Fix:** one environment is saturating its chain lock: ask that app to send larger batches (fewer transactions). If it persists, record the measured ceiling in the TSD and revisit ADR 0003.

## Chain verification fails

- **Symptom:** "Verify chain" shows "Broken at seq N"; `catena_chain_verify_failures_total` increased.
- **Check:** `curl --cookie "catena_session=<token>" http://localhost:8080/v1/environments/<env_id>/chain/verify` and inspect the event at that `seq` in psql.
- **Fix:** treat as a security incident. Do not "repair" the row. Preserve a `pg_dump`, find who had database superuser access, compare against backups to see what changed.
- **Escalate to:** owner; write a postmortem.

## API down

- **Symptom:** `/healthz` fails; dashboard returns 502.
- **Check:** `docker compose -f deploy/docker-compose.yml logs --tail=200 api`.
- **Fix:** `docker compose -f deploy/docker-compose.yml restart api`. If it fails at startup, read the config error it prints (missing env var, `DEV_SESSION_TOKEN` in production).
- **Roll back if the fix fails:** [Roll back](#roll-back).

## Rate limited

- **Symptom:** an app sees `429`; `catena_rate_limited_total` increases.
- **Check:** request logs filtered by `key_id`.
- **Fix:** if traffic is legitimate, raise `RATE_LIMIT_RPS` / `RATE_LIMIT_BURST` and restart the API. If not, revoke the key.

## Migration failed

- **Symptom:** `migrate` exits non-zero; `api` does not start.
- **Check:** `docker compose -f deploy/docker-compose.yml logs migrate`.
- **Fix:** fix the migration and re-run `make migrate`. If golang-migrate reports a dirty version, inspect what applied, fix by hand, then force the version with the `migrate` binary *(Phase 2: exact flag documented then)*.

## Sign-in fails

- **Symptom:** GitHub callback shows an error page.
- **Check:** API logs for `oauth` errors; confirm `GITHUB_CLIENT_ID`, `GITHUB_CLIENT_SECRET` and the callback URL `<PUBLIC_WEB_ORIGIN>/auth/github/callback` in the GitHub OAuth app settings.
- **Fix:** correct the settings and restart the API. During local development use `DEV_SESSION_TOKEN` instead (ADR 0009).

## Key leaked

- **Symptom:** a `ctn_` key appears in a repo, log or chat, or unexpected events show up.
- **Fix:** in the dashboard Keys page, create a new key (max 2 active), deploy it to the app, revoke the leaked key. Revocation is immediate (no cache).
- **Then:** filter events by that environment and time window to see what the key wrote.

## Web down

- **Symptom:** dashboard does not load; ingest still works.
- **Check:** `docker compose -f deploy/docker-compose.yml logs --tail=100 web`.
- **Fix:** `docker compose -f deploy/docker-compose.yml restart web`.

## Suggested alerts (not shipped in v1)

| Alert | Rule |
|---|---|
| API not ready | `/readyz` failing for 2 minutes |
| Chain broken | `increase(catena_chain_verify_failures_total[1h]) > 0` |
| Ingest slow | p95 `catena_ingest_duration_seconds` above the Phase 2 baseline × 3 for 10 minutes |
| Heavy rejection | `rate(catena_events_rejected_total[5m])` above a threshold set after launch |
