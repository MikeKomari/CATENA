# 0005. Keys are write-only, hashed, prefixed and shown once

- **Status:** Accepted
- **Date:** 2026-12-07

## Context
A leaked key should do as little damage as possible, and a database leak should not leak usable keys.

## Decision
We chose **write-only keys stored as `SHA-256(key)`, with a visible prefix, shown in full only once** over reversible storage or slow password hashing.

- Format: `ctn_live_` or `ctn_test_` (from the environment's kind) followed by 32 random bytes in base62.
- Stored: hex SHA-256 of the key, the prefix, the last 4 characters, who created it, created / last-used / revoked times.
- Write-only: a key can call only `POST /v1/events`. It never reaches dashboard endpoints.
- At most 2 active keys per environment, so rotation needs no downtime: create new, deploy, revoke old.
- The environment, app and workspace come from the key, never from the request body.
- Full keys are never logged; gitleaks has a rule for the `ctn_` prefix.

## Alternatives considered
| Option | Why not |
|---|---|
| Encrypted (reversible) keys | Lets us show the key again, but a stolen encryption key exposes every API key. |
| bcrypt / argon2 hashing | Needed for low-entropy passwords; keys have 256 bits of entropy, and a slow hash would add tens of milliseconds to every ingest request. |
| Read + write keys | A leaked key would also leak audit history. |

## Consequences
- Good: a database dump does not contain usable keys; a leaked key cannot read anything.
- Good: the prefix makes keys recognisable to secret scanners and humans.
- Bad: a lost key cannot be recovered, only replaced.
- Accepted risk: accepting a plain SHA-256 because the input is 256 bits of randomness, which makes brute force impractical.
