# Runbook

What to do when Catena Audit misbehaves. Every command runs from the repo root and was checked against the v1 code. Placeholders look like `<env_id>`. Compose commands pass `--env-file .env` because the compose file lives in `deploy/` and needs the passwords from the root `.env`.

## Deploy

```bash
make up
```

On first run this creates `.env` from `.env.example` with random database passwords and a dev session token. For production, edit `.env` first: `APP_ENV=production`, an `https` `PUBLIC_WEB_ORIGIN`, GitHub OAuth credentials, and an empty `DEV_SESSION_TOKEN` (the API and dashboard refuse to start otherwise).

`make up` builds the images, starts `postgres`, runs `migrate` to completion, then starts `api` and `web`, and returns when all are healthy. Confirm:

```bash
curl -fsS http://localhost:8080/readyz
```

```bash
make demo
```

`make demo` creates a demo app, sends four events through the SDK and fails unless verify returns ok.

## Publish the SDK

The SDK is published to public npm as `@mikekomari/catena` from the owner's npm account. Bump `version` in `sdk/ts/package.json`, then:

```bash
cd sdk/ts && npm login && npm publish
```

`npm publish` runs the type check and tests first and publishes with public access. Confirm with `npm view @mikekomari/catena version`.

## Back up

```bash
docker compose --env-file .env -f deploy/docker-compose.yml exec -T postgres pg_dump -U postgres -Fc catena > catena-$(date +%F).dump
```

To restore onto a fresh volume: start only PostgreSQL, create the roles, load the dump, then start the rest. The dump carries the schema version, so `migrate` does nothing on top of it.

```bash
docker compose --env-file .env -f deploy/docker-compose.yml up -d --wait postgres
```

```bash
docker compose --env-file .env -f deploy/docker-compose.yml run --rm --entrypoint /usr/local/bin/migrate migrate bootstrap
```

```bash
docker compose --env-file .env -f deploy/docker-compose.yml exec -T postgres pg_restore -U postgres -d catena < <backup-file>.dump
```

```bash
make up
```

Then run "Verify chain" for each environment.

## Roll back

1. Check out the previous release tag and rebuild: `git checkout <previous-tag>` then `make up`.
2. Do not run down-migrations that drop data. Migrations are additive, so the previous API version works against the newer schema.
3. Confirm with `curl -fsS http://localhost:8080/readyz` and a dashboard "Verify chain".

## Database down

- **Symptom:** `/readyz` returns 503; ingest returns 503.
- **Check:** `docker compose --env-file .env -f deploy/docker-compose.yml ps postgres` and `docker compose --env-file .env -f deploy/docker-compose.yml logs --tail=100 postgres`.
- **Fix:** `docker compose --env-file .env -f deploy/docker-compose.yml up -d postgres`; the API reconnects on its own (pgx pool). Apps' SDKs keep retrying and replay their queues; idempotency stops double writes.
- **Roll back if the fix fails:** restore from the latest backup (`pg_dump` output) into a fresh volume, then run "Verify chain" for each environment.
- **Escalate to:** owner (single operator in v1).

## Disk full

- **Symptom:** inserts fail with "No space left on device" in PostgreSQL logs.
- **Check:** `docker system df` and `docker compose --env-file .env -f deploy/docker-compose.yml exec postgres df -h /var/lib/postgresql/data`.
- **Fix:** free host disk or grow the volume. Never delete rows from `events`; it breaks the chain and the trigger blocks it.
- **Escalate to:** owner.

## Slow ingest

- **Symptom:** p95 of `catena_ingest_duration_seconds` rises.
- **Check:** `curl -s http://localhost:8080/metrics | grep catena_ingest_duration`; open psql with `docker compose --env-file .env -f deploy/docker-compose.yml exec postgres psql -U postgres -d catena`; in psql, `SELECT pid, wait_event, query FROM pg_stat_activity WHERE datname = 'catena';` for lock waits on `chain_heads`.
- **Fix:** one environment is saturating its chain lock: ask that app to send larger batches (fewer transactions). If it persists, record the measured ceiling in the TSD and revisit ADR 0003.

## Chain verification fails

- **Symptom:** "Verify chain" shows "Broken at seq N"; `catena_chain_verify_failures_total` increased.
- **Check:** re-run "Verify chain" on the environment's Events page (or `curl --cookie "catena_session=<token>" http://localhost:3000/v1/environments/<env_id>/chain/verify`), then inspect the event at that `seq` in psql: `SELECT * FROM events WHERE environment_id = '<env_id>' AND seq = <N>;`. `make tamper-demo` shows what this looks like.
- **Fix:** treat as a security incident. Do not "repair" the row. Preserve a `pg_dump`, find who had database superuser access, compare against backups to see what changed.
- **Escalate to:** owner; write a postmortem.

## API down

- **Symptom:** `/healthz` fails; ingest connections fail; the dashboard returns 5xx.
- **Check:** `docker compose --env-file .env -f deploy/docker-compose.yml logs --tail=200 api`.
- **Fix:** `docker compose --env-file .env -f deploy/docker-compose.yml restart api`. If it fails at startup, read the config error it prints (missing env var, `DEV_SESSION_TOKEN` in production).
- **Roll back if the fix fails:** [Roll back](#roll-back).

## Rate limited

- **Symptom:** an app sees `429`; `catena_rate_limited_total` increases.
- **Check:** the metric is not split by key, and logs do not carry the key id (a known gap). Look at "Last used" on each environment's Keys page to find the busy key.
- **Fix:** if traffic is legitimate, raise `RATE_LIMIT_RPS` / `RATE_LIMIT_BURST` and restart the API. If not, revoke the key.

## Migration failed

- **Symptom:** `migrate` exits non-zero; `api` does not start.
- **Check:** `docker compose --env-file .env -f deploy/docker-compose.yml logs migrate`.
- **Fix:** fix the migration and re-run `make migrate`. If golang-migrate reports a dirty version, inspect what applied, fix by hand, then mark the version as applied:

```bash
docker compose --env-file .env -f deploy/docker-compose.yml run --rm --entrypoint /usr/local/bin/migrate migrate version
```

```bash
docker compose --env-file .env -f deploy/docker-compose.yml run --rm --entrypoint /usr/local/bin/migrate migrate force <version>
```

## Sign-in fails

- **Symptom:** GitHub callback shows an error page.
- **Check:** API logs for `oauth` errors; confirm `GITHUB_CLIENT_ID`, `GITHUB_CLIENT_SECRET` and the callback URL `<PUBLIC_WEB_ORIGIN>/auth/github/callback` in the GitHub OAuth app settings.
- **Fix:** correct the settings and restart the API. During local development use `DEV_SESSION_TOKEN` instead (ADR 0009).

## Key leaked

- **Symptom:** a `ctn_` key appears in a repo, log or chat, or unexpected events show up.
- **Fix:** in the dashboard Keys page, create a new key (max 2 active), deploy it to the app, revoke the leaked key. Revocation is immediate (no cache).
- **Then:** filter events by that environment and time window to see what the key wrote.

## Web down

- **Symptom:** dashboard does not load; ingest still works (apps call the API directly).
- **Check:** `docker compose --env-file .env -f deploy/docker-compose.yml logs --tail=100 web`.
- **Fix:** `docker compose --env-file .env -f deploy/docker-compose.yml restart web`.

## Suggested alerts (not shipped in v1)

| Alert | Rule |
|---|---|
| API not ready | `/readyz` failing for 2 minutes |
| Chain broken | `increase(catena_chain_verify_failures_total[1h]) > 0` |
| Ingest slow | p95 `catena_ingest_duration_seconds` above 120 ms (3 × the measured 40 ms single-writer baseline) for 10 minutes |
| Heavy rejection | `rate(catena_events_rejected_total[5m])` above a threshold set after launch |
