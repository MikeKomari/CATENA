# 0007. Dashboard sign-in with GitHub OAuth, no passwords

- **Status:** Accepted
- **Date:** 2026-12-07

## Context
The first users are developers who already have GitHub accounts. Storing passwords means building reset, lockout and breach handling.

## Decision
We chose **GitHub OAuth as the only sign-in method** over our own passwords, because it removes password storage entirely and matches the audience. Sessions are stored server-side; the browser holds an opaque session cookie (`HttpOnly`, `Secure` except on localhost, `SameSite=Lax`).

## Alternatives considered
| Option | Why not |
|---|---|
| Email + password | Password storage, reset and lockout flows to build and secure. |
| Magic-link email | Needs an email provider and deliverability work. |

## Consequences
- Good: no password data to leak.
- Bad: depends on GitHub availability for new sign-ins; existing sessions keep working while GitHub is down.
- Bad: users without GitHub cannot sign in (acceptable for the v1 audience).
- See ADR 0009 for the local-development bypass.
