# Failure modes

What can break in Catena Audit, how we notice, and what happens next. Every detection signal listed exists in the v1 code; where none exists the row says `none yet`.

| Component | Failure | How we detect it | What users see | What happens automatically | What a human does |
|---|---|---|---|---|---|
| PostgreSQL | Down or unreachable | `/readyz` returns 503; ingest `503` in the access log (`status` field) | Ingest returns 503; dashboard shows errors | SDK retries with backoff and keeps events in its bounded queue; oldest dropped when full (`onDrop`) | [Database down](runbook.md#database-down) |
| PostgreSQL | Disk full | Insert errors in logs; `/readyz` may still pass | Ingest 5xx | SDK retries | [Disk full](runbook.md#disk-full) |
| PostgreSQL | Slow / lock contention on one environment's chain head | p95 of `catena_ingest_duration_seconds` rises | Slower ingest for that environment only | Requests wait for the lock; other environments unaffected | [Slow ingest](runbook.md#slow-ingest) |
| Chain | Stored event edited or deleted outside the API | Verify returns `ok: false`; `catena_chain_verify_failures_total` increments | Red "Broken at seq N" in the dashboard | Nothing; data is not auto-repaired | [Chain verification fails](runbook.md#chain-verification-fails) |
| API | Process crash or restart | `/healthz` fails; container restarts in Compose | Brief 502 from the dashboard proxy; ingest connection errors | Compose restart policy restarts it; SDK retries; in-flight batch transactions roll back (no partial chain writes) | [API down](runbook.md#api-down) |
| API | Bad deploy (new image misbehaves) | Error rate in logs, `/readyz`, failed CI end-to-end job (`make demo`, `make tamper-demo`, `make rewrite-demo`) | Errors on some or all endpoints | None | [Roll back](runbook.md#roll-back) |
| API | Out of memory | Container OOM-killed, restarts | As crash | Restart | [API down](runbook.md#api-down) |
| API | Rate limit hit by a busy app | `catena_rate_limited_total`; `429` responses | App's SDK slows down | SDK honours `Retry-After` and retries | [Rate limited](runbook.md#rate-limited) |
| Migrations | Migration fails | `migrate` container exits non-zero; `api` does not start (depends on it) | Stack does not come up | None | [Migration failed](runbook.md#migration-failed) |
| GitHub OAuth | GitHub down or slow | Callback errors in logs | New sign-ins fail; existing sessions keep working | None | [Sign-in fails](runbook.md#sign-in-fails) |
| Secrets | `GITHUB_CLIENT_SECRET` missing or wrong | API refuses to start in production; callback errors otherwise | Sign-in fails | Startup check | [Sign-in fails](runbook.md#sign-in-fails) |
| Secrets | API key leaked | gitleaks in CI (for repo leaks); otherwise none yet | Unexpected events in an environment | Rate limit caps the damage; key is write-only and environment-scoped | [Key leaked](runbook.md#key-leaked) |
| Secrets | `DEV_SESSION_TOKEN` set in production | API and web refuse to start | Stack does not come up | Startup check | Remove the variable and restart |
| SDK (client side) | App process crashes with queued events | none yet (v1 has no heartbeat) | Missing events | None; accepted v1 risk | Outbox SDK is the later fix |
| Caddy (production) | Certificate cannot be issued or renewed (DNS wrong, port 80/443 blocked) | `docker compose --env-file .env.prod -f deploy/docker-compose.prod.yml logs caddy`; browsers and SDKs report TLS errors | Dashboard and ingest unreachable over HTTPS | Caddy retries issuance with backoff | [Deploy to the VM](runbook.md#deploy-to-the-vm-production): check DNS and firewall |
| VM (production) | VM down or rebooting | Uptime check from outside (none shipped) | Everything unavailable | Containers restart with Docker (`unless-stopped`); SDKs queue and retry | Start the VM; `make prod-up` |
| Checkpoints | `CHECKPOINT_SIGNING_KEY` missing | API logs "checkpoints off" at startup; endpoints return 503; `make prod-up` warns | Checkpoints page says signing is off | Ingest and verify keep working | [Checkpoints](runbook.md#checkpoints-and-offline-verify): generate a key and restart |
| Checkpoints | Signing key lost or replaced | New checkpoints carry a different `key_id` | Older checkpoints fail offline with the new public key | None | Keep every public key you ever used; verify old checkpoints with the old one ([Rotate the signing key](runbook.md#rotate-the-signing-key)) |
| Checkpoints | Refused because the chain is broken | `catena_checkpoints_total{result="chain_broken"}`; `409` naming the `seq` | Create button shows the broken `seq` | Nothing is signed; the hourly loop keeps refusing | [Chain verification fails](runbook.md#chain-verification-fails) |
| Chain | Whole chain rewritten by a superuser or VM root (hashes recomputed) | Server verify still says ok; only `catena-verify` against a checkpoint kept off the VM catches it (exit 1) | Nothing on the server | None | [Checkpoints and offline verify](runbook.md#checkpoints-and-offline-verify); treat as a security incident |
| Export | Stream cut off (network, server restart) | Download is short; `catena-verify` reports a missing `seq` or a checkpoint beyond the file | Partial file | None | Download again |
| Dashboard | `web` down | Compose health check fails; browser cannot load the page | Dashboard unavailable; ingest unaffected (apps call `api` directly) | Compose restart | [Web down](runbook.md#web-down) |

**Gaps (no detection yet):** no alerting stack ships with v1; logs and rate-limit metrics do not identify the key; client-side event loss is invisible to the server; a leaked key that is not committed to a repo is only noticed by unexpected events.
