# 0008. The dashboard calls the API through a same-origin proxy

- **Status:** Accepted
- **Date:** 2026-12-07

## Context
The dashboard (Next.js) and the API (Go) are separate processes. If the browser called the API on another origin, session cookies would need `SameSite=None` and the API would need CORS with credentials, both common sources of security bugs.

## Decision
We chose **Next.js rewrites that forward `/v1/*` and `/auth/*` from the dashboard's origin to the Go API** over cross-origin calls with CORS, so the session cookie stays same-site and the API serves no CORS headers.

## Alternatives considered
| Option | Why not |
|---|---|
| Browser calls API cross-origin with CORS + credentials | Cookie must be `SameSite=None`; CORS misconfiguration risk. |
| Next.js server components / BFF that re-implements calls | More code; the API contract stops being the only interface. |

## Consequences
- Good: `SameSite=Lax` cookies, no CORS, one origin to protect.
- Good: the API still checks the `Origin` header on state-changing requests.
- Bad: one extra network hop for dashboard calls (not for ingest, which apps call directly).
