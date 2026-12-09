#!/usr/bin/env bash
# Creates .env from .env.example with random passwords and a dev session token.
# Does nothing if .env exists, so it never overwrites your settings.
set -euo pipefail
cd "$(dirname "$0")/.."
[[ -f .env ]] && exit 0

rand() { od -An -N24 -tx1 /dev/urandom | tr -d ' \n'; }
su=$(rand) owner=$(rand) app=$(rand) dev=$(rand)
cp=$(head -c 32 /dev/urandom | base64)
sed -e "s/change-me-superuser/$su/g" \
    -e "s/change-me-owner/$owner/g" \
    -e "s/change-me-app/$app/g" \
    -e "s/^DEV_SESSION_TOKEN=.*/DEV_SESSION_TOKEN=$dev/" \
    -e "s|^CHECKPOINT_SIGNING_KEY=.*|CHECKPOINT_SIGNING_KEY=$cp|" \
    .env.example > .env
chmod 600 .env
echo "Created .env with random passwords, a dev session token (development only) and a checkpoint signing key."
