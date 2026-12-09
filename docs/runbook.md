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

## Deploy to the VM (production)

Catena runs on the owner's VM next to its existing PostgreSQL 16 ([ADR 0010](adr/0010-single-vm-with-host-postgres.md)): `migrate`, `api` and `web` in Docker on the host network, and Caddy serving HTTPS on one domain. Tested end to end against PostgreSQL 16.16.

**Once, before the first deploy**

1. **DNS:** point an A record for your Catena domain (e.g. `audit.example.com`) at the VM's public IP.
2. **Firewall:** allow inbound 80 and 443. Keep 5432, 3000 and 8080 closed to the internet. With ufw:

```bash
sudo ufw allow 80,443/tcp
```

3. **PostgreSQL superuser password**, if `postgres` only uses peer login (the Debian/Ubuntu default):

```bash
sudo -u postgres psql -c '\password postgres'
```

PostgreSQL must accept password logins on `127.0.0.1` (the default `host all all 127.0.0.1/32 scram-sha-256` line in `pg_hba.conf`). Nothing else in its configuration changes.

4. **GitHub OAuth app:** GitHub, Settings, Developer settings, OAuth Apps, New. Homepage `https://<domain>`, callback `https://<domain>/auth/github/callback`. Copy the client id and a new client secret.

**Deploy**

```bash
git clone <repo-url> catena && cd catena
```

```bash
make prod-env
```

Edit `.env.prod`: the domain, the superuser password in `DATABASE_URL_SUPERUSER`, and the GitHub client id and secret. The two Catena role passwords are already generated. If 3000 or 8080 are taken on the VM, change `CATENA_WEB_PORT` / `CATENA_API_PORT`.

```bash
make prod-up
```

`make prod-up` refuses to run while placeholders remain. The first run creates the `catena` database, the `catena_owner` and `catena_app` roles and the tables, then starts everything; Caddy fetches the certificate within a minute. Then:

1. Open `https://<domain>`, sign in with GitHub, add CHROMIQ with environments `prod` (live) and `preview` (test), then LEXI the same way.
2. Follow `https://<domain>/docs` in each app (or copy the AI assistant prompt from the setup screen).
3. **Remove the `DATABASE_URL_SUPERUSER` line** from `.env.prod`. Later deploys only need the owner role.

**Check**

```bash
docker compose --env-file .env.prod -f deploy/docker-compose.prod.yml ps
```

```bash
curl -fsS http://127.0.0.1:8080/readyz
```

```bash
curl -s -o /dev/null -w '%{http_code}\n' https://<domain>/metrics
```

The last one must print `404`: health and metrics are only reachable on the VM itself.

**Upgrade:** `git pull && make prod-up`. Migrations run first; `api` starts only if they succeed.

**Nightly backup:** `scripts/backup.sh` dumps the database as `catena_owner` into `/var/backups/catena` and keeps 14 days (`BACKUP_DIR`, `KEEP_DAYS` override). It uses the VM's own `pg_dump` 16. Add to root's crontab (`sudo crontab -e`):

```bash
15 3 * * * cd /path/to/catena && ./scripts/backup.sh >> /var/log/catena-backup.log 2>&1
```

Copy the dumps off the VM too (another disk or object storage): a backup on the same VM does not survive losing the VM.

**Restore on the VM:** stop Catena (`make prod-down`), put `DATABASE_URL_SUPERUSER` back in `.env.prod`, recreate the database and roles, load the dump, then start again:

```bash
sudo -u postgres dropdb catena
```

```bash
docker compose --env-file .env.prod -f deploy/docker-compose.prod.yml run --rm --entrypoint /usr/local/bin/migrate migrate bootstrap
```

```bash
sudo -u postgres pg_restore -d catena /var/backups/catena/<file>.dump
```

```bash
make prod-up
```

Then run "Verify chain" for each environment, and remove the superuser line again.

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

`CHECKPOINT_SIGNING_KEY` is not in the dump. Back it up separately ([Checkpoints and offline verify](#checkpoints-and-offline-verify)); restoring with a different key still works, but new checkpoints get a new `key_id`.

## Checkpoints and offline verify

Signed checkpoints ([ADR 0011](adr/0011-signed-checkpoints-and-offline-verify.md)) only protect you if copies live somewhere the VM cannot reach.

1. **Keep the public key.** Any environment's Checkpoints tab shows it (or `curl --cookie "catena_session=<token>" https://<domain>/v1/checkpoint-key`). Save it with its `key_id` in your password manager or notes. It is not secret.
2. **Copy checkpoints off the VM.** Best: [publish them to GitHub](#publish-checkpoints-to-github) automatically. Otherwise, weekly: Checkpoints tab → "Download all", and store the files on your laptop or cloud drive, not on the VM.
3. **Back up the signing key separately** from database backups: copy `CHECKPOINT_SIGNING_KEY` from `.env.prod` into your password manager. Never paste it into chat, tickets or logs.
4. **Verify offline** on your own machine, from a checkout of this repo: Events tab → "Export all (NDJSON)", then run the command below.

```bash
go run ./cmd/catena-verify -export <file>.ndjson -checkpoint <checkpoints>.json -public-key <base64-public-key>
```

Exit 0: the chain is intact and matches every checkpoint. Exit 1: tampering or a bad signature; the output names the `seq`; treat it as a security incident ([Chain verification fails](#chain-verification-fails)). Exit 2: wrong arguments or an unreadable file.

## Publish checkpoints to GitHub

Optional, but it removes the need to download checkpoints by hand ([ADR 0012](adr/0012-publish-checkpoints-to-github.md)).

1. On GitHub, create a **private** repository, for example `catena-checkpoints`, with a README so `main` exists.
2. Settings → Rules (or Branches) → protect `main`: block force pushes and block deletion. This keeps every published checkpoint in git history even if a file is later changed.
3. Create a fine-grained personal access token: only that repository, permission **Contents: Read and write**, nothing else. Set an expiry you will notice and put a renewal reminder in your calendar.
4. In `.env.prod` set `CHECKPOINT_PUBLISH_REPO=<owner>/catena-checkpoints`, `CHECKPOINT_PUBLISH_TOKEN=<token>` (never paste it into chat or tickets), then `make prod-up`.
5. Confirm: the API log says "publishing checkpoints off the VM"; after you press "Create checkpoint", a file appears under `checkpoints/` within seconds.

**Verify from the repository** on your own machine. Use the public key you saved yourself, not only the one in the repository.

```bash
git clone git@github.com:<owner>/catena-checkpoints.git
```

```bash
go run ./cmd/catena-verify -export <file>.ndjson -checkpoint catena-checkpoints -public-key <base64-public-key>
```

Checkpoint files are only ever added. This should print nothing; any line means a file was changed or deleted, which is a security incident:

```bash
git -C catena-checkpoints log --diff-filter=MD --name-only --format=%h
```

**If publishing fails:** read the API log line ("checkpoint publish failed"); HTTP 401 or 403 means the token expired or lost access (make a new one, step 3); 404 means the repository name or branch is wrong. Pending checkpoints are sent on the next run.

## No events from an app

- **Symptom:** an alert "no events from APP / ENV for N days" ([ADR 0014](adr/0014-silence-alert.md)), or the environment's Events page shows nothing recent.
- **Check, in order:**
  1. The app's hosting settings (Vercel → Project → Settings → Environment Variables): `CATENA_API_KEY` and `CATENA_ENDPOINT` exist for Production. The SDK turns itself off quietly when the key is missing.
  2. The environment's Keys tab: the key the app uses is still active (not revoked).
  3. The app's logs (Vercel → Logs): search for `[audit]`; CHROMIQ and LEXI log "disabled", "dropped" and "not recorded" lines there.
  4. The environment's Setup → "Send test event" in the dashboard: if it arrives, Catena is fine and the problem is in the app.
- **Fix:** restore the variable or create a new key, redeploy the app, then sign in once to produce an event. The alert re-arms on the next event.
- **False alarm** (the app was simply unused): raise `ALERT_SILENCE_AFTER` in `.env.prod` (for example `96h`) or set it to `0`, then `make prod-up`.

## Rotate the signing key

Do this if the key may have leaked or the VM was compromised. If the key is simply lost, do the same; nothing already signed is affected.

1. Save the current public key and `key_id` first; you need them to check older checkpoints.
2. Generate a new key with `openssl rand -base64 32`, put it in `CHECKPOINT_SIGNING_KEY` in `.env.prod`, then `make prod-up`.
3. The API logs the new `key_id`. Create a checkpoint for each environment, download them, and save the new public key.
4. Old checkpoints stay valid under the old public key: run `catena-verify` once per key.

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
- **Also arrives as:** an "audit chain broken" message in the alert channel, if `ALERT_WEBHOOK_URL` is set.
- **Fix:** treat as a security incident. Do not "repair" the row. Run `catena-verify` on a fresh export against your off-VM checkpoints to learn whether older events were also rewritten. Preserve a `pg_dump`, find who had database superuser access, compare against backups to see what changed.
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

## Alerts

**Shipped** ([ADR 0013](adr/0013-alert-webhook.md)): set `ALERT_WEBHOOK_URL` in `.env.prod` to a Slack or Discord incoming-webhook URL (Slack: create an app → Incoming Webhooks; Discord: channel settings → Integrations → Webhooks). Treat the URL like a password. Then `make prod-up` and `make prod-alert-test`; a "test message" should appear in the channel.

| Alert in the channel | Meaning | What to do |
|---|---|---|
| audit chain broken (possible tampering) | Verify or the hourly checkpoint run found an edited, missing or reordered event | [Chain verification fails](#chain-verification-fails) |
| checkpoint repository holds a different file | Someone wrote a checkpoint under this key that the API did not sign | Security incident; check `git log` in the repository |
| checkpoints are not reaching GitHub | Publishing failed three runs in a row | [Publish checkpoints to GitHub](#publish-checkpoints-to-github): usually an expired token |
| no events from APP / ENV for N days | A live environment that used to send events has been quiet longer than `ALERT_SILENCE_AFTER` (default 48 h) | [No events from an app](#no-events-from-an-app) |

The same alert repeats at most every 6 hours. Delivery results are in `catena_alerts_total{result}`. Alerts need the API running, so also keep an outside uptime check on `https://<domain>/` (any free uptime monitor).

**Suggested rules** if you later add Prometheus and Alertmanager:

| Alert | Rule |
|---|---|
| API not ready | `/readyz` failing for 2 minutes |
| Chain broken | `increase(catena_chain_verify_failures_total[1h]) > 0` |
| Alerts not delivered | `increase(catena_alerts_total{result="failed"}[1h]) > 0` |
| Ingest slow | p95 `catena_ingest_duration_seconds` above 120 ms (3 × the measured 40 ms single-writer baseline) for 10 minutes |
| Heavy rejection | `rate(catena_events_rejected_total[5m])` above a threshold set after launch |
