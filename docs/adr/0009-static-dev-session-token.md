# 0009. A static dev session token replaces GitHub sign-in during local development

- **Status:** Accepted
- **Date:** 2026-12-07

## Context
Registering a GitHub OAuth app and clicking through sign-in on every reset slows local development and tests. The owner asked for a way to turn OAuth off while developing, and chose a static token.

## Decision
We chose **a static session token from `DEV_SESSION_TOKEN`** over a "sign in as dev user" route.

- At startup, if `DEV_SESSION_TOKEN` is set, the API provisions a fixed dev user through the same code path as a first GitHub sign-in (so the workspace is created the same way), and stores a session row for `SHA-256(token)`.
- The dashboard proxy adds the cookie `catena_session=<token>` to proxied requests that carry no session cookie, so the dashboard is signed in without any click. Tests and curl send the cookie directly.
- The API and the dashboard **refuse to start** if `DEV_SESSION_TOKEN` is set while `APP_ENV=production`, and the token must be at least 32 characters.

## Alternatives considered
| Option | Why not |
|---|---|
| Dev sign-in route behind a flag | Exercises the sign-in redirect too, but is one more HTTP route that must never be reachable in production. |
| Always use GitHub OAuth locally | Real but slow; needs a GitHub OAuth app per developer. |

## Consequences
- Good: zero-click sign-in locally and in integration tests; GitHub OAuth is built last (Phase 3).
- Bad: the OAuth redirect and callback are not exercised in daily development; they get their own tests.
- Accepted risk: accepting that a misconfigured deployment could expose a known session, because both processes refuse to start with the token in production and `.env.example` leaves it empty.
