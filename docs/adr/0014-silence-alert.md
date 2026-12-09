# 0014. Alert when a live environment stops sending events

- **Status:** Proposed (built on `feat/v2`, awaiting owner acceptance)
- **Date:** 2026-12-09
- **Extends:** [ADR 0013](0013-alert-webhook.md) (same webhook, one more alert)

## Context
The SDK turns itself off quietly when `CATENA_API_KEY` is missing, and a revoked key or a broken deploy stops events without any error a person would see. Catena cannot see events that never arrive. The PRD lists "SDK heartbeats" as out of scope, and the open question on volume means we do not know how quiet a healthy app can be.

## Decision
We chose **a server-side silence check: once an hour, every live environment (kind `live`, not the system app) whose newest event is older than `ALERT_SILENCE_AFTER` (default 48 h) sends one alert through the ADR 0013 webhook**, over SDK heartbeats.

- Only environments that have received at least one event are checked; a new app is never "silent".
- One alert per silence: it names the app, the environment and when the last event arrived, and is not repeated until a new event arrives and the environment goes quiet again. A restart may repeat it once.
- `ALERT_SILENCE_AFTER=0` turns the check off. It runs only when `ALERT_WEBHOOK_URL` is set.
- The check reads the head event of each chain by primary key: one small query per hour.

## Alternatives considered
| Option | Why not |
|---|---|
| SDK heartbeats (the SDK pings every N minutes) | Serverless functions (Vercel) have no long-running process to send them; a missing key means no SDK is running to send anything either. |
| Per-environment thresholds set in the dashboard | Better for apps with very different traffic, but needs a schema change, API and UI. One global setting first; per-environment later if the default proves noisy. |

## Consequences
- Good: a broken integration is noticed within a day or two instead of at the next investigation.
- Bad: a genuinely quiet app (no sign-ins for two days) raises a false alarm. Raise `ALERT_SILENCE_AFTER` or set it to 0.
- Accepted risk: accepting one global threshold, because only two apps use Catena and their volume is still unknown (PRD open question 1).
