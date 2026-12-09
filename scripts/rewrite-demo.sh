#!/usr/bin/env bash
# Shows what signed checkpoints add (ADR 0011). The attacker has superuser
# access, rewrites an event AND recomputes every later hash, so the server's
# own verify still says ok. A checkpoint the owner saved earlier, checked
# offline with catena-verify, catches it.
set -euo pipefail
cd "$(dirname "$0")/.."
set -a; source .env; set +a
WEB="${PUBLIC_WEB_ORIGIN:-http://localhost:3000}"
COMPOSE=(docker compose --env-file .env -f deploy/docker-compose.yml)
call() { curl -fsS -H "Origin: $WEB" -H "Content-Type: application/json" "$@"; }
json() { node -e 'let s="";process.stdin.on("data",d=>s+=d).on("end",()=>{const v=process.argv[1].split(".").reduce((o,k)=>o?.[k],JSON.parse(s));console.log(typeof v==="object"?JSON.stringify(v):v)})' "$1"; }
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT

echo "Creating a fresh demo app with 4 events…"
./scripts/demo.sh >/dev/null
env_id=$(cat .demo-env)

echo "Owner saves a signed checkpoint and the public key off the server."
status=$(curl -sS -o "$work/checkpoint.json" -w '%{http_code}' -X POST -H "Origin: $WEB" "$WEB/v1/environments/$env_id/checkpoints")
[[ "$status" == 201 ]] || { echo "Checkpoint not created (HTTP $status). Set CHECKPOINT_SIGNING_KEY in .env and run make up." >&2; exit 1; }
pub=$(call "$WEB/v1/checkpoint-key" | json public_key)
echo "  checkpoint: seq $(json seq <"$work/checkpoint.json"), key_id $(json key_id <"$work/checkpoint.json")"
echo

echo "Attacker (database superuser): set seq 3's actor to mallory and recompute every later hash and the head."
call "$WEB/v1/environments/$env_id/events/export?format=ndjson" >"$work/before.ndjson"
go run ./scripts/rewrite-chain -seq 3 -actor mallory <"$work/before.ndjson" |
  "${COMPOSE[@]}" exec -T postgres psql -q -v ON_ERROR_STOP=1 -U postgres -d catena
server=$(call "$WEB/v1/environments/$env_id/chain/verify")
echo "  server verify: $server"
[[ "$server" == *'"ok":true'* ]] || { echo "Expected the rewrite to fool server verify." >&2; exit 1; }
echo

echo "Owner exports the log and checks it offline against the saved checkpoint:"
call "$WEB/v1/environments/$env_id/events/export?format=ndjson" >"$work/after.ndjson"
go build -o "$work/catena-verify" ./cmd/catena-verify
set +e
"$work/catena-verify" -export "$work/after.ndjson" -checkpoint "$work/checkpoint.json" -public-key "$pub" | sed 's/^/  /'
code=${PIPESTATUS[0]}
set -e
if [[ "$code" == 1 ]]; then
  echo "Rewrite detected offline, although the server said ok."
else
  echo "Expected catena-verify to exit 1, got $code." >&2
  exit 1
fi
