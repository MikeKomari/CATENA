# 0004. App authentication with one API key per app environment

- **Status:** Accepted
- **Date:** 2026-12-07

## Context
The top requirement is that a new app sends its first event within 5 minutes of signing in. Authentication must be strong enough for audit data but trivial to set up.

## Decision
We chose **an API key per app environment, sent as `Authorization: Bearer <key>`**, over mTLS client certificates, because a key is one environment variable to set, while certificates need issuing, distribution, renewal and proxy configuration.

## Alternatives considered
| Option | Why not |
|---|---|
| mTLS client certificates | Stronger (no bearer secret on the wire), but onboarding takes far longer than 5 minutes and breaks behind many TLS-terminating proxies. |

## Consequences
- Good: setup is "paste one env var".
- Good: a key is bound to one environment, so a leaked test key cannot write production records.
- Bad: a key is a bearer secret; anyone holding it can write events to that environment.
- Accepted risk: accepting bearer-key theft risk because keys are write-only, scoped to one environment, rate-limited and revocable (see ADR 0005).
