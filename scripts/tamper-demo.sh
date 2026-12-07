#!/usr/bin/env bash
# Shows tamper evidence: edits one stored event as the database superuser
# (bypassing both append-only layers), then runs verify, which names the seq.
set -euo pipefail
cd "$(dirname "$0")/.."
set -a; source .env; set +a
WEB="${PUBLIC_WEB_ORIGIN:-http://localhost:3000}"
COMPOSE=(docker compose --env-file .env -f deploy/docker-compose.yml)

echo "Creating a fresh demo app with 4 events…"
./scripts/demo.sh >/dev/null
env_id=$(cat .demo-env)
verify() { curl -fsS "$WEB/v1/environments/$env_id/chain/verify"; }

echo "Before: $(verify)"
echo
echo "As the postgres superuser: disable the append-only trigger, rewrite seq 3, re-enable it."
"${COMPOSE[@]}" exec -T postgres psql -q -v ON_ERROR_STOP=1 -U postgres -d catena <<SQL
BEGIN;
ALTER TABLE events DISABLE TRIGGER events_no_update_delete;
UPDATE events
   SET metadata = jsonb_set(metadata, '{to}', '"attacker@evil.test"')
 WHERE environment_id = '$env_id' AND seq = 3;
ALTER TABLE events ENABLE TRIGGER events_no_update_delete;
COMMIT;
SQL
echo "  seq 3 (settings.update) now says invoice_email was changed to attacker@evil.test"
echo
result=$(verify)
echo "After:  $result"
if [[ "$result" == *'"ok":false'* && "$result" == *'"broken_seq":3'* ]]; then
  echo "Tampering detected at seq 3."
else
  echo "Expected verify to fail at seq 3." >&2
  exit 1
fi
