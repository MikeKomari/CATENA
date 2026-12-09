# 0013. Security alerts through one chat webhook

- **Status:** Proposed (built on `feat/v2`, awaiting owner acceptance)
- **Date:** 2026-12-09

## Context
Catena detects the things that matter most (a broken chain, a checkpoint that will not sign, a conflicting file in the checkpoint repository), but only records them in logs and metrics. v1 ships no alerting stack, and the owner runs one VM without Prometheus or Alertmanager. In practice a broken chain is noticed only when someone opens the dashboard and presses "Verify". The runbook lists suggested alerts that nothing sends.

## Decision
We chose **one optional outgoing webhook, `ALERT_WEBHOOK_URL`, that receives a short JSON message accepted by both Slack and Discord incoming webhooks**, over running Prometheus with Alertmanager or sending e-mail.

- Sent for: chain verification failure (dashboard verify), a checkpoint refused because the chain is broken or a checkpointed event changed, a conflicting file in the checkpoint repository, and publishing failing three runs in a row.
- Body: `{"text": "...", "content": "..."}` (Slack reads `text`, Discord reads `content`). It names the problem, the environment id, the `seq` and the reason, plus a dashboard link when known. Never event contents, `metadata`, keys or tokens.
- The same alert (same kind, environment and `seq`) is sent at most once every 6 hours per API process, so a broken chain checked every hour does not flood the channel.
- Delivery runs in the background with a 10 s timeout and up to three attempts; it never slows a request. Result in `catena_alerts_total{result}` (`sent`, `failed`, `suppressed`).
- The URL holds the channel's secret, so it is treated like a password: never logged or echoed in errors. It must be `https` in production.
- `api alert-test` sends a test message, so the owner can check the setup once.

## Alternatives considered
| Option | Why not |
|---|---|
| Prometheus and Alertmanager in the Compose stack | The right tool at scale, but two more services and their configuration for four alert rules on one VM. The metrics stay, so this remains the upgrade path. |
| E-mail (SMTP) | Needs SMTP credentials and deliverability work (SPF, spam folders). The owner already uses chat for app notifications. |
| An external uptime or log service | Another account and data leaving the VM; logs carry ids we would rather keep local. |

## Consequences
- Good: the owner hears about tampering within the hour (checkpoint runs) or as soon as anyone presses "Verify".
- Bad: alerts depend on the API process running. A dead API sends nothing; an outside uptime check still covers that (runbook).
- Accepted risk: accepting in-memory de-duplication, because one API instance runs ([ADR 0010](0010-single-vm-with-host-postgres.md)); a restart may repeat an alert once.
- Accepted risk: accepting that an alert can be lost if the webhook is down for all three attempts, because the same condition is detected again on the next hourly run and the log and metric still record it.
