# 0006. TLS only in v1; per-request HMAC signing later

- **Status:** Accepted
- **Date:** 2026-12-07

## Context
Request signing (HMAC over the body and a timestamp) stops replay and protects against a key captured from a TLS-terminating proxy log. It also adds SDK and clock-skew complexity.

## Decision
We chose **TLS for transport security with a bearer key** over per-request HMAC signing for v1, because it keeps the curl quick-start to one line. HMAC is planned for high-assurance clients.

## Alternatives considered
| Option | Why not (for v1) |
|---|---|
| HMAC-signed requests | Every client needs signing code and synced clocks; the curl snippet stops being copy-paste. |

## Consequences
- Good: simplest possible client integration.
- Bad: a captured request can be replayed; idempotency on `event_id` turns replays of the same event into `duplicate`, but new events can be forged with a stolen key.
- Accepted risk: accepting replay and forgery with a stolen key because keys are write-only, environment-scoped, rate-limited and revocable.
