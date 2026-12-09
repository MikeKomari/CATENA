# 0012. Publish checkpoints to a private GitHub repository

- **Status:** Proposed (built on `feat/v2`, awaiting owner acceptance)
- **Date:** 2026-12-09

## Context
Signed checkpoints ([ADR 0011](0011-signed-checkpoints-and-offline-verify.md)) only protect events if a copy lives somewhere the VM cannot change. Today the owner has to click "Download all" and store the file. People forget, so in practice the window between off-VM copies grows from one hour to weeks. ADR 0011 named "publish heads to a third party" as the next step.

## Decision
We chose **to commit every new checkpoint, and each public key, as a file in a private GitHub repository the owner controls, using the GitHub contents API and a fine-grained token limited to that one repository**, over a generic webhook or object storage.

- Settings: `CHECKPOINT_PUBLISH_REPO` (`owner/name`), `CHECKPOINT_PUBLISH_TOKEN` (fine-grained, Contents read and write, that repository only), `CHECKPOINT_PUBLISH_BRANCH` (default `main`). Set both repo and token, or neither. The token is never logged.
- Layout: `keys/<key_id>.pub` (base64 public key) and `checkpoints/<environment_id>/<seq, 12 digits>-<key_id>.json` (the signed checkpoint). One commit per file.
- When: after each checkpoint the API creates, and on every `CHECKPOINT_INTERVAL` tick for anything not yet published. A table `checkpoint_publications` (append-only, like `checkpoints`) records what was published, so a failure is retried on the next tick and nothing is sent twice.
- Idempotent: if the file already exists with the same bytes, it counts as published. If it exists with different bytes, nothing is overwritten; the API logs an error and counts `conflict`, because that means someone else wrote a checkpoint under this key.
- `catena-verify -checkpoint <dir>` reads every checkpoint file under a folder, so the owner can `git clone` the repository and verify against all of it.
- The owner turns on branch protection for the branch: block force pushes and deletion. Git history then keeps every checkpoint ever published, even if the file is later changed.

## Alternatives considered
| Option | Why not |
|---|---|
| Generic HTTPS webhook (HMAC-signed) | Simple for us, but the owner would need to build and host a receiver that stores files safely. Moves the problem instead of solving it. |
| Object storage with write-once lock (S3 Object Lock, R2) | Strong immutability, but adds a cloud account, a bucket policy and an SDK. More setup than the owner's existing GitHub account. |
| Keep manual downloads only | Free, but relies on a habit; the protection window grows silently. |

## Consequences
- Good: off-VM copies happen automatically within one checkpoint interval, with git history as an independent record and GitHub's commit timestamps as a second clock.
- Good: verification for the owner becomes `git clone` plus one `catena-verify` command.
- Bad: one outbound dependency (api.github.com) and one more secret on the VM. If GitHub is down, publishing waits; checkpoints are still created and stored locally.
- Accepted risk: accepting that root on the VM can read the token and add or change files in the repository, because it cannot rewrite git history while force pushes are blocked, and the token cannot change branch protection (it has no administration permission).
- Accepted risk: accepting one commit per checkpoint (up to 24 per environment per day at the default interval), because that is small for a git repository; raise `CHECKPOINT_INTERVAL` if it grows.
