#!/usr/bin/env bash
# `make prod-env`: creates .env.prod with random passwords for Catena's two
# database roles. Never overwrites an existing .env.prod.
set -euo pipefail
cd "$(dirname "$0")/.."
if [[ -f .env.prod ]]; then
  echo ".env.prod already exists; not touching it."
  exit 0
fi
rand() { od -An -N24 -tx1 /dev/urandom | tr -d ' \n'; }
cp=$(head -c 32 /dev/urandom | base64)
sed -e "s/GENERATED_OWNER/$(rand)/" -e "s/GENERATED_APP/$(rand)/" \
    -e "s|GENERATED_CHECKPOINT|$cp|" .env.prod.example > .env.prod
chmod 600 .env.prod
echo "Created .env.prod. Fill in every CHANGE_ME (domain, superuser password, GitHub OAuth), then run: make prod-up"
