# 0003. PostgreSQL with our own per-environment hash chain

- **Status:** Accepted
- **Date:** 2026-12-07

## Context
Records must be tamper-evident: anyone who edits or removes a stored event must be detectable. Building the chain ourselves is also part of the portfolio goal.

## Decision
We chose **PostgreSQL 17 plus our own hash chain** over immudb, because PostgreSQL is familiar to run, back up and query, and the chain logic is small enough to own. Each event's hash is `SHA-256(prev_hash || canonical_json(record))`. Each environment has its own chain, and a `chain_heads` row per environment is locked (`SELECT … FOR UPDATE`) while an event is appended, so two writers can never fork the chain.

## Alternatives considered
| Option | Why not |
|---|---|
| immudb | Purpose-built and stronger, but a less familiar database to operate, and it hides the mechanism we want to build and explain. |
| Plain PostgreSQL, no chain | Simple, but a database admin could edit a row without trace. |

## Consequences
- Good: one database for everything; standard tooling; tamper detection by re-walking the chain.
- Bad: a superuser can still rewrite the whole chain consistently; detecting that needs signed checkpoints published elsewhere (out of scope for v1).
- Accepted risk: accepting that writes are serialized per environment (one append at a time per chain), which caps throughput per environment, because v1 volume is small. The cap will be measured in Phase 2 and recorded in the TSD.
