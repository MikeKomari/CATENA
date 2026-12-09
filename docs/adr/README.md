# Architecture Decision Records

Each record explains one decision: the problem, what we chose, what we rejected and what risk we accepted. Accepted records are binding; to change one, write a new record that supersedes it.

| # | Title | Status | Date |
|---|---|---|---|
| [0001](0001-push-events-over-https.md) | Apps push events to one HTTPS ingest API | Accepted | 2026-12-07 |
| [0002](0002-dedicated-audit-pipeline.md) | A dedicated audit pipeline, not OpenTelemetry or Loki | Accepted | 2026-12-07 |
| [0003](0003-postgres-with-own-hash-chain.md) | PostgreSQL with our own per-environment hash chain | Accepted | 2026-12-07 |
| [0004](0004-api-key-per-environment.md) | App authentication with one API key per app environment | Accepted | 2026-12-07 |
| [0005](0005-write-only-hashed-keys.md) | Keys are write-only, hashed, prefixed and shown once | Accepted | 2026-12-07 |
| [0006](0006-tls-only-no-hmac-in-v1.md) | TLS only in v1; per-request HMAC signing later | Accepted | 2026-12-07 |
| [0007](0007-github-oauth-sign-in.md) | Dashboard sign-in with GitHub OAuth, no passwords | Accepted | 2026-12-07 |
| [0008](0008-same-origin-dashboard-proxy.md) | The dashboard calls the API through a same-origin proxy | Accepted | 2026-12-07 |
| [0009](0009-static-dev-session-token.md) | A static dev session token replaces GitHub sign-in during local development | Accepted | 2026-12-07 |
| [0010](0010-single-vm-with-host-postgres.md) | Production runs on the owner's VM, using its PostgreSQL 16, behind Caddy | Accepted | 2026-12-09 |
| [0011](0011-signed-checkpoints-and-offline-verify.md) | Signed checkpoints, a full export and an offline verifier | Accepted | 2026-12-09 |
| [0012](0012-publish-checkpoints-to-github.md) | Publish checkpoints to a private GitHub repository | Accepted | 2026-12-09 |
| [0013](0013-alert-webhook.md) | Security alerts through one chat webhook | Accepted | 2026-12-09 |
| [0014](0014-silence-alert.md) | Alert when a live environment stops sending events | Proposed | 2026-12-09 |
