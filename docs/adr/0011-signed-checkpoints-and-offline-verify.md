# 0011. Signed checkpoints, a full export and an offline verifier

- **Status:** Proposed (built on `feat/v2`, awaiting owner acceptance)
- **Date:** 2026-12-09

## Context
The hash chain ([ADR 0003](0003-postgres-with-own-hash-chain.md)) detects an edit made by someone who cannot recompute hashes. It does not stop someone with superuser access to the database, or root on the VM ([ADR 0010](0010-single-vm-with-host-postgres.md)), from rewriting events and recomputing every hash after them: `verify` would then report `ok`. A check that runs on that same server cannot catch this, because the server is what was compromised. The PRD listed "signed checkpoints" as out of scope for v1; the owner asked for v2 features on 2026-12-09.

## Decision
We chose **Ed25519-signed checkpoints that the owner keeps off the VM, plus a full NDJSON export and an offline verifier (`catena-verify`) that recomputes the chain on the owner's own machine** over a server-side "verify against checkpoint" endpoint or publishing heads to a third-party service.

- A **checkpoint** states "environment E had `seq` N with head hash H at time T". The payload is canonicalized with JCS and signed with Ed25519, prefixed with the domain string `catena-checkpoint-v1\n`. `key_id` is the first 16 hex characters of SHA-256 of the public key.
- The signing key is a 32-byte seed in `CHECKPOINT_SIGNING_KEY` (base64). Unset means checkpoints are off: the endpoints answer `503`. It is never logged.
- Before signing, the API verifies the events added since the previous checkpoint, so it never signs a chain that is already broken.
- The API creates a checkpoint on demand and every `CHECKPOINT_INTERVAL` (default 1 h) for each environment whose head moved. Checkpoints are stored in an append-only `checkpoints` table, guarded like `events`.
- **Export:** `GET …/events/export?format=ndjson` streams every event in `seq` order with its hashes; `format=csv` streams a filtered, spreadsheet-safe view for people.
- **Offline verifier:** `catena-verify -export events.ndjson -checkpoint cp.json -public-key …` recomputes every hash from genesis and checks each saved checkpoint's signature and head hash against the export. It uses the same `internal/chain` code as the server.

## Alternatives considered
| Option | Why not |
|---|---|
| Server-side "verify this checkpoint" endpoint only | Runs on the machine under suspicion; a compromised server can answer `ok`. Useful only as a convenience, so it was not built. |
| Publish heads to a third party (a GitHub repo, a transparency log) | Stronger and automatic, but adds an outbound dependency and a credential on the VM. A later step; the checkpoint format already suits it. |
| No signature, just copy `seq` + hash off the VM | Works for the owner's own copies, but a signature lets anyone holding the public key check that a checkpoint file came from this Catena and was not edited. Costs one standard-library call. |

## Consequences
- Good: tampering with any event at or before a checkpoint the owner holds is detected offline, even if the attacker had full control of the VM and recomputed every hash.
- Good: the export doubles as a portable, verifiable copy of the log.
- Bad: protection depends on the owner copying checkpoints off the VM (download from the dashboard, or keep backups elsewhere). The runbook says how.
- Accepted risk: accepting that the signing key lives on the VM, so root on the VM can sign forged *new* checkpoints, because copies already held elsewhere cannot be changed and still expose a rewrite of older events. Moving signing off the VM is the upgrade path.
- Accepted risk: accepting that events after the newest off-VM checkpoint are protected only by the on-server chain, because checkpoints run hourly by default; lower `CHECKPOINT_INTERVAL` to narrow the window.
