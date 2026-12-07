# 0002. A dedicated audit pipeline, not OpenTelemetry or Loki

- **Status:** Accepted
- **Date:** 2026-12-07

## Context
Most teams already ship logs through a log pipeline. Audit records answer "who did what, to what, when", and must be complete and provably unchanged. Log pipelines are built for volume and are allowed to lose data.

## Decision
We chose **a dedicated audit API and store** over sending audit events through OpenTelemetry logs or Loki, because log pipelines may sample, batch-drop or reorder data and do not make records tamper-evident.

## Alternatives considered
| Option | Why not |
|---|---|
| OpenTelemetry logs to an existing backend | Collectors may sample or drop under pressure; no per-record acknowledgement; no hash chain. |
| Loki | Same loss model; retention and compaction can rewrite storage; no integrity proof. |

## Consequences
- Good: a strict schema, per-event acknowledgement and a verifiable chain.
- Bad: apps integrate one more endpoint alongside their normal logging.
- Accepted risk: accepting a second pipeline to run because audit integrity is the product.
