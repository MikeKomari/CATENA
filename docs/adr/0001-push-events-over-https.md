# 0001. Apps push events to one HTTPS ingest API

- **Status:** Accepted
- **Date:** 2026-12-07

## Context
Each audit event is an individual record that must not be lost. Client apps (CHROMIQ, LEXI and later others) may run behind NAT, on serverless platforms or on laptops, where the audit service cannot reach them. Expected v1 volume is small (see the PRD open questions for the exact numbers).

## Decision
We chose **apps push events over HTTPS to a single ingest endpoint (`POST /v1/events`)** over pull-based scraping and over a message queue in between, because push works wherever the app runs and a queue adds a system to run without buying anything at this volume.

## Alternatives considered
| Option | Why not |
|---|---|
| Pull (Prometheus-style scraping) | The service must reach every app; scrapes sample state over time, but audit events are discrete records that must each arrive. |
| Queue in between (Kafka, NATS) | One more stateful system to run, secure and monitor. Useful at high volume or with many consumers; v1 has neither. |

## Consequences
- Good: one simple integration path (an HTTP call or the SDK); works from any network that can make outbound HTTPS.
- Good: the API answers each event with `created`/`duplicate`, so the app knows what was stored.
- Bad: if the API is down, events wait in the app's SDK buffer (memory only in v1).
- Accepted risk: accepting that events can be lost if the app crashes while the API is unreachable, because the in-memory SDK queue is the v1 design; the transactional outbox SDK is the later fix.
