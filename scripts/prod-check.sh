#!/usr/bin/env bash
# Refuses to deploy with placeholder or unsafe production settings.
set -euo pipefail
cd "$(dirname "$0")/.."
[[ -f .env.prod ]] || { echo "No .env.prod. Run: make prod-env" >&2; exit 1; }
problems=()
grep -q "CHANGE_ME" .env.prod && problems+=("replace every CHANGE_ME in .env.prod")
grep -q "GENERATED_" .env.prod && problems+=("role passwords not generated: recreate .env.prod with make prod-env")
grep -Eq '^CHECKPOINT_SIGNING_KEY=.+' .env.prod || problems+=("set CHECKPOINT_SIGNING_KEY (openssl rand -base64 32), or signed checkpoints stay off (ADR 0011)")
grep -Eq '^CHECKPOINT_PUBLISH_REPO=.+' .env.prod || echo "note: CHECKPOINT_PUBLISH_REPO is empty, so checkpoints are not copied off the VM automatically (ADR 0012)"
grep -Eq '^ALERT_WEBHOOK_URL=https://.+' .env.prod || echo "note: ALERT_WEBHOOK_URL is empty, so a broken chain is only visible in the dashboard (ADR 0013)"
grep -Eq '^DEV_SESSION_TOKEN=.+' .env.prod && problems+=("remove DEV_SESSION_TOKEN (development only, ADR 0009)")
if [[ "$(stat -c %a .env.prod 2>/dev/null || stat -f %Lp .env.prod)" != "600" ]]; then
  problems+=("chmod 600 .env.prod (it holds database passwords)")
fi
if (( ${#problems[@]} )); then
  printf 'Not deploying:\n' >&2
  printf '  - %s\n' "${problems[@]}" >&2
  exit 1
fi
